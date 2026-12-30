import { useCallback, useEffect, useLayoutEffect, useRef, useState } from "react";
import { Link, useLocation, useNavigate, useNavigationType, useSearchParams } from "react-router-dom";
import { restoreProject, searchArchive, searchArchiveProject } from "../../api/client";
import { useUiStore } from "../../store/uiStore";
import type { ArchiveProjectGroup, ArchiveResult } from "../../api/types";
import { useAgentStore } from "../../store/agentStore";
import { Badge } from "../../components/ui";
import { useMutation, useQueryClient } from "@tanstack/react-query";
import { QUERY_KEYS, useProjects, useRoles } from "../../api/config";
import { projectTitle } from "../../lib/labels";
import { personaIdentityLabel } from "../../lib/personas";
import type { ProjectResponse } from "../../schemas/project";
import { RoomList } from "../thinktank/RoomList";
import { RetainedFollowUps } from "../followUps/RetainedFollowUps";

function useDebounce<T>(value: T, delay: number): T {
  const [debounced, setDebounced] = useState(value);
  useEffect(() => {
    const t = setTimeout(() => setDebounced(value), delay);
    return () => clearTimeout(t);
  }, [value, delay]);
  return debounced;
}

function StateBadge({ active, archived }: { active: boolean; archived: boolean }) {
  return (
    <Badge variant={!archived && active ? "info" : "neutral"}>
      {archived ? "Archived" : active ? "Running" : "Stopped"}
    </Badge>
  );
}

function highlightedSnippet(snippet: string, query: string) {
  // Literal visual cues only: the server remains authoritative for FTS matches.
  const terms = Array.from(query.matchAll(/"([^"]*)"|(\S+)/gu), (match) => match[1] ?? match[2])
    .filter(Boolean).sort((a, b) => b.length - a.length);
  if (!terms.length) return snippet;
  const pattern = terms.map((term) => term.replace(/[.*+?^${}()|[\]\\]/g, "\\$&")).join("|");
  return snippet.split(new RegExp(`(${pattern})`, "giu")).map((part, index) => (
    index % 2 ? <mark key={index}>{part}</mark> : part
  ));
}

function ArchiveRow({ result, query, onClick }: { result: ArchiveResult; query: string; onClick: () => void }) {
  const { data: roles } = useRoles();
  const { data: projects } = useProjects();
  const project = projectTitle(projects, result.project);
  const linked = useAgentStore((state) => state.agents[result.agent_id]?.side_chat?.active);
  return (
    <li className="archive-row" data-slot="result" data-state={result.active ? "active" : "inactive"} role="button" tabIndex={0} onClick={onClick} onKeyDown={(e) => e.key === "Enter" && onClick()}>
      <div className="archive-row-top" data-slot="metadata">
        <span className="archive-name">{result.name}{linked && " · Side Chat"}</span>
        <StateBadge active={result.active} archived={result.archived} />
      </div>
      <div className="archive-row-sub" data-slot="metadata">
        <span>{[personaIdentityLabel(result.role, roles?.[result.role]), project].filter(Boolean).join(" · ")}</span>
        <span>{[result.backend, result.model, result.effort, result.fast ? "Fast mode" : "Normal speed"].filter(Boolean).join(" · ")}</span>
      </div>
      {result.snippet && (
        <p className="archive-snippet" data-slot="snippet">{highlightedSnippet(result.snippet, query)}</p>
      )}
      {result.matched_in && result.matched_in.length > 0 && (
        <div className="archive-match-tags" data-slot="tags">
          {result.matched_in.map((m) => (
            <span key={m} className="archive-match-tag">{m}</span>
          ))}
        </div>
      )}
      <div className="archive-row-meta" data-slot="metadata">
        <span>{result.turn_count} turns</span>
        <span>{result.files_touched} files</span>
        <span>{result.commands_run} cmds</span>
        <span className="archive-updated">updated {new Date(result.updated_at).toLocaleString()}</span>
      </div>
    </li>
  );
}

const archiveReturnKey = ["archive-return"];
type ArchiveRows = { results: ArchiveResult[]; total: number };
type ArchiveReturn = {
  origin: string;
  search: string;
  results: ArchiveProjectGroup[];
  total: number;
  searchMode: "full_text" | "metadata" | null;
  projects: Map<string, ArchiveRows>;
  scrollY: number;
};

export function ArchivePage() {
  const navigate = useNavigate();
  const location = useLocation();
  const navigationType = useNavigationType();
  const pushError = useUiStore((state) => state.pushError);
  const queryClient = useQueryClient();
  const [search, setSearch] = useSearchParams();
  const q = search.get("q") ?? "";
  const debouncedQ = useDebounce(q, 250);
  const [restoreView] = useState(() => {
    const view = queryClient.getQueryData<ArchiveReturn>(archiveReturnKey);
    const returnKey = navigationType === "POP" ? location.key : location.state?.archiveReturnKey;
    return view?.search === location.search && view.origin === returnKey ? view : undefined;
  });
  const [results, setResults] = useState<ArchiveProjectGroup[]>(restoreView?.results ?? []);
  const [total, setTotal] = useState(restoreView?.total ?? 0);
  const [searchMode, setSearchMode] = useState<"full_text" | "metadata" | null>(restoreView?.searchMode ?? null);
  const projectRows = useRef(new Map<string, ArchiveRows>());
  const [loading, setLoading] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const abortRef = useRef<AbortController | null>(null);
  const handleProjectError = useCallback((message: string) => {
    pushError("Load project archive failed", message);
  }, [pushError]);

  const load = useCallback(async (query: string, offset: number, append: boolean, rendered: ArchiveProjectGroup[] = []) => {
    if (abortRef.current) abortRef.current.abort();
    const ac = new AbortController();
    abortRef.current = ac;
    setLoading(true);
    setError(null);
    try {
      const resp = await searchArchive(query, 50, offset, ac.signal);
      const raw = resp.results ?? [];
      // Retain a defensive compatibility projection for an older server during
      // a rolling upgrade; the grouped API is authoritative for new responses.
      let page = normalizeGroups(raw);
      if (append) {
        const seen = new Set(rendered.map((group) => group.project));
        const duplicate = page.some((group) => seen.has(group.project));
        if (duplicate) {
          const head = await searchArchive(query, 50, 0, ac.signal);
          page = mergeGroups(normalizeGroups(head.results ?? []), page);
        }
      }
      if (!ac.signal.aborted) {
        setResults((current) => append ? mergeGroups(current, page) : page);
        setTotal(resp.total);
        setSearchMode(resp.search_mode === "full_text" ? "full_text" : "metadata");
      }
    } catch (err: unknown) {
      if (!ac.signal.aborted) {
        setError(err instanceof Error ? err.message : "Failed to load archive");
      }
    } finally {
      if (!ac.signal.aborted) setLoading(false);
    }
  }, []);

  const restoredQuery = useRef(restoreView ? debouncedQ : null);
  useEffect(() => {
    if (restoredQuery.current === debouncedQ) return;
    restoredQuery.current = null;
    void load(debouncedQ, 0, false);
  }, [debouncedQ, load]);
  useLayoutEffect(() => {
    if (!restoreView) return;
    const frame = requestAnimationFrame(() => window.scrollTo(0, restoreView.scrollY));
    return () => cancelAnimationFrame(frame);
  }, [restoreView]);

  const restore = useMutation({
    mutationFn: restoreProject,
    onSuccess: (project) => {
      queryClient.setQueryData<Record<string, Omit<ProjectResponse, "project">>>(QUERY_KEYS.projects, (current) => (
        current ? { ...current, [project.project]: { ...current[project.project], ...project, archived: false } } : current
      ));
      void queryClient.invalidateQueries({ queryKey: QUERY_KEYS.projects });
      setResults((current) => current.map((group) => (
        group.project === project.project ? { ...group, project_status: "active" } : group
      )));
      void load(debouncedQ, 0, false);
    },
    onError: (err) => pushError("Restore project failed", err instanceof Error ? err.message : String(err)),
  });

  const handleClick = (result: ArchiveResult) => {
    if (q === debouncedQ) queryClient.setQueryData<ArchiveReturn>(archiveReturnKey, {
      origin: location.key,
      search: location.search, results, total, searchMode,
      projects: new Map(projectRows.current), scrollY: window.scrollY,
    });
    navigate(result.archived ? `/archive/${result.agent_id}` : `/agent/${result.agent_id}`, {
      state: { archiveSearch: location.search, archiveReturnKey: location.key },
    });
  };

  const searchPlaceholder = searchMode === "full_text"
    ? "Search agents, roles, projects, transcript…"
    : searchMode === "metadata"
      ? "Search agents, roles, projects, backends…"
      : "Search archive…";

  return (
    <section className="archive-page" data-ui="archive" data-state={error ? "error" : loading ? "loading" : results.length === 0 ? "empty" : undefined}>
      <div className="archive-header" data-slot="header">
        <h1>Archive</h1>
        <Link to="/">Back to Dashboard</Link>
      </div>
      <div className="archive-search" data-slot="search">
        <input
          type="search"
          placeholder={searchPlaceholder}
          value={q}
          onChange={(e) => setSearch(e.target.value ? { q: e.target.value } : {}, { replace: true })}
          aria-label="Search archive"
          aria-describedby="archive-search-scope"
        />
        {/* total counts project groups; each group loads its own agent rows. */}
        {total > 0 && <span className="archive-count">{total} {debouncedQ ? "matching " : ""}project{total !== 1 ? "s" : ""}</span>}
      </div>
      <p className="archive-search-scope" id="archive-search-scope">
        {searchMode === "full_text"
          ? "All terms must match within one indexed item: a metadata record, transcript turn, annotation, or older session transcript."
          : searchMode === "metadata"
            ? "This build searches session metadata only; transcript text and snippets are unavailable."
            : "Loading search capabilities…"}
      </p>
      {error && <p className="archive-error">{error}</p>}
      {loading && results.length === 0 && <p className="archive-loading">Loading…</p>}
      {!loading && !error && results.length === 0 && (
        <p className="archive-empty">{q ? `No results for "${q}"` : "No archived agents yet. Stopped agents remain on their project dashboard."}</p>
      )}
      <ul className="archive-list" data-slot="results">
        {results.map((group) => (
          <ArchiveProjectRows
            key={JSON.stringify([debouncedQ, group.project])}
            group={group}
            query={debouncedQ}
            onClick={handleClick}
            onError={handleProjectError}
            initial={restoredQuery.current === debouncedQ ? restoreView?.projects.get(group.project) : undefined}
            remembered={projectRows.current}
            onRestore={() => restore.mutate(group.project)}
            restoring={restore.isPending && restore.variables === group.project}
          />
        ))}
      </ul>
      {results.length < total && (
        <div className="form-actions">
          <button type="button" disabled={loading} onClick={() => void load(debouncedQ, results.length, true, results)}>
            {loading ? "Loading…" : "Load more"}
          </button>
        </div>
      )}
      {/* Rooms are fetched separately and never enter the agent archive
          results (FS-05.R39, TS-03.R55). */}
      <RoomList title="Retained room history" emptyText="No Think Tanks yet." />
      <RetainedFollowUps />
    </section>
  );
}

function ArchiveProjectRows({
  group, query, onClick, onError, onRestore, restoring, initial, remembered,
}: {
  group: ArchiveProjectGroup;
  query: string;
  onClick: (result: ArchiveResult) => void;
  onError: (message: string) => void;
  onRestore: () => void;
  restoring: boolean;
  initial?: ArchiveRows;
  remembered: Map<string, ArchiveRows>;
}) {
  const [restored] = useState(initial);
  const [results, setResults] = useState<ArchiveResult[]>(restored?.results ?? []);
  const [total, setTotal] = useState(restored?.total ?? 0);
  const [loaded, setLoaded] = useState(Boolean(restored));
  const [loading, setLoading] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const resultsRef = useRef(results);
  const abortRef = useRef<AbortController | null>(null);
  const requestGeneration = useRef(0);

  useEffect(() => {
    resultsRef.current = results;
    if (!loaded) return;
    remembered.set(group.project, { results, total });
    return () => { remembered.delete(group.project); };
  }, [group.project, loaded, remembered, results, total]);

  const load = useCallback(async (offset: number, append: boolean) => {
    abortRef.current?.abort();
    const ac = new AbortController();
    abortRef.current = ac;
    const generation = ++requestGeneration.current;
    const isCurrent = () => generation === requestGeneration.current && !ac.signal.aborted;
    setLoading(true);
    setError(null);
    try {
      const page = await searchArchiveProject(group.project, query, 50, offset, ac.signal);
      let incoming = page.results ?? [];
      if (append && incoming.some((result) => resultsRef.current.some((current) => current.agent_id === result.agent_id))) {
        const head = await searchArchiveProject(group.project, query, 50, 0, ac.signal);
        incoming = mergeAgentRows(head.results ?? [], incoming);
      }
      if (isCurrent()) {
        setResults((current) => append ? mergeAgentRows(current, incoming) : incoming);
        setTotal(page.total);
        setLoaded(true);
      }
    } catch (err: unknown) {
      if (isCurrent()) {
        const message = err instanceof Error ? err.message : "Failed to load project archive";
        setError(message);
        onError(message);
      }
    } finally {
      if (isCurrent()) setLoading(false);
    }
  }, [group.project, onError, query]);

  useEffect(() => {
    if (!restored) void load(0, false);
    return () => {
      requestGeneration.current += 1;
      abortRef.current?.abort();
    };
  }, [load, restored]);

  return (
    <li className="archive-project-group">
      <h2>
        {group.title} <small>{group.project_status === "archived" ? "Archived project" : "Active project"} · {group.archived_agent_count} archived agent{group.archived_agent_count !== 1 ? "s" : ""}</small>
        {group.project_status === "archived" && <button type="button" disabled={restoring} onClick={onRestore}>{restoring ? "Restoring…" : "Restore project"}</button>}
      </h2>
      <ul>{results.map((result) => <ArchiveRow key={result.agent_id} result={result} query={query} onClick={() => onClick(result)} />)}</ul>
      {error && (
        <div className="form-error" role="alert">
          <p>Could not load this project's archived agents.</p>
          <button type="button" disabled={loading} onClick={() => void load(results.length, results.length > 0)}>
            {loading ? "Retrying…" : "Retry"}
          </button>
        </div>
      )}
      {results.length < total && (
        <div className="form-actions">
          <button type="button" disabled={loading} onClick={() => void load(results.length, true)}>{loading ? "Loading…" : "Load more agents"}</button>
        </div>
      )}
    </li>
  );
}

function normalizeGroups(raw: ArchiveProjectGroup[]): ArchiveProjectGroup[] {
  if (raw.length === 0 || Array.isArray(raw[0]?.results)) return raw.map((group) => ({ ...group, results: group.results ?? [] }));
  const groups = new Map<string, ArchiveProjectGroup>();
  for (const result of raw as unknown as ArchiveResult[]) {
    const group = groups.get(result.project) ?? { project: result.project, title: result.project, color: [128, 128, 128], project_status: "active" as const, archived_agent_count: 0, results: [] };
    group.results.push(result);
    groups.set(result.project, group);
  }
  return [...groups.values()];
}

function mergeGroups(current: ArchiveProjectGroup[], page: ArchiveProjectGroup[]): ArchiveProjectGroup[] {
  const merged = new Map(current.map((group) => [group.project, { ...group, results: [...group.results] }]));
  for (const incoming of page) {
    const group = merged.get(incoming.project) ?? { ...incoming, results: [] };
    const ids = new Set(group.results.map((result) => result.agent_id));
    group.results.push(...incoming.results.filter((result) => !ids.has(result.agent_id)));
    merged.set(incoming.project, group);
  }
  return [...merged.values()];
}

function mergeAgentRows(current: ArchiveResult[], page: ArchiveResult[]) {
  const known = new Set(current.map((result) => result.agent_id));
  return [...current, ...page.filter((result) => !known.has(result.agent_id))];
}
