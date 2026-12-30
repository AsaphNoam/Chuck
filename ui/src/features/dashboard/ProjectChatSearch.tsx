import { forwardRef, useEffect, useLayoutEffect, useRef, useState, type RefObject } from "react";
import * as Dialog from "@radix-ui/react-dialog";
import { useNavigate } from "react-router-dom";
import { searchArchiveProject } from "../../api/client";
import type { ArchiveResult } from "../../api/types";
import { Button } from "../../components/ui";
import { useAgentStore } from "../../store/agentStore";

export function searchResultPath(row: ArchiveResult) {
  const path = `/${row.archived ? "archive" : "agent"}/${encodeURIComponent(row.agent_id)}`;
  if (!row.search_ref || row.location_status !== "reference") return path;
  const ref = row.search_ref;
  return `${path}?${new URLSearchParams({ search_doc: String(ref.document_id), search_rev: ref.content_sha256, search_start: String(ref.start_byte), search_end: String(ref.end_byte) })}`;
}

/** The header's Search chats icon (FS-05.R55). It only asks the page's one search owner to
 *  open, so the owner and its query survive the header remounting between grid states. */
export const ProjectChatSearchButton = forwardRef<HTMLButtonElement, { onOpen: () => void }>(function ProjectChatSearchButton({ onOpen }, ref) {
  return <button ref={ref} type="button" className="ad-button-icon" aria-label="Search chats" title="Search chats (⌘K)" aria-keyshortcuts="Meta+K Control+K" aria-haspopup="dialog" onClick={onOpen}>
    <svg className="ad-icon" viewBox="0 0 16 16" width="16" height="16" fill="none" stroke="currentColor" strokeWidth="1.75" strokeLinecap="round" aria-hidden="true" focusable="false"><circle cx="7" cy="7" r="4.5" /><path d="M10.5 10.5 14 14" /></svg>
  </button>;
});

/** The page's one search owner (FS-05.R55): ⌘K, the dialog and the last query. Render it once
 *  per project page, keyed by project, outside anything that remounts with the grid's agent
 *  count, so no prior project's query survives navigation and no agent change closes it. */
export function ProjectChatSearch({ project, projectTitle, open, onOpenChange, returnFocusRef }: { project: string; projectTitle?: string; open: boolean; onOpenChange: (open: boolean) => void; returnFocusRef: RefObject<HTMLElement | null> }) {
  const [query, setQuery] = useState("");
  const openRef = useRef(onOpenChange);
  openRef.current = onOpenChange;
  useEffect(() => {
    const onKeyDown = (event: KeyboardEvent) => {
      if (event.key.toLowerCase() !== "k" || event.altKey || event.shiftKey || !(event.metaKey || event.ctrlKey)) return;
      // Another dialog keeps its own keyboard; the shortcut does nothing over it.
      if (event.defaultPrevented || document.querySelector('[role="dialog"], [role="alertdialog"]')) return;
      event.preventDefault();
      openRef.current(true);
    };
    window.addEventListener("keydown", onKeyDown);
    return () => window.removeEventListener("keydown", onKeyDown);
  }, []);
  return <Dialog.Root open={open} onOpenChange={onOpenChange}>
    <Dialog.Portal>
      <Dialog.Overlay className="dialog-overlay" data-ui="dialog" data-slot="overlay" />
      <Dialog.Content className="dialog-content project-chat-dialog" data-ui="dialog" data-slot="content" data-variant="default" aria-describedby={undefined}
        onCloseAutoFocus={(event) => { event.preventDefault(); returnFocusRef.current?.focus(); }}>
        <Dialog.Title data-slot="title">Search chats in {projectTitle || project}</Dialog.Title>
        <ProjectChatSearchField project={project} inDialog initialQuery={query} onQueryChange={setQuery} onChoose={() => onOpenChange(false)} />
        <div className="project-chat-actions" data-slot="actions">
          <Dialog.Close asChild><Button type="button">Cancel</Button></Dialog.Close>
        </div>
      </Dialog.Content>
    </Dialog.Portal>
  </Dialog.Root>;
}

/** The search field and its results (FS-05.R46–R53). In the dialog the results list sits
 *  under the field and Escape belongs to the dialog; elsewhere they drop down. */
export function ProjectChatSearchField({ project, inDialog = false, initialQuery = "", onQueryChange, onChoose }: { project: string; inDialog?: boolean; initialQuery?: string; onQueryChange?: (query: string) => void; onChoose?: () => void }) {
  const navigate = useNavigate();
  const agents = useAgentStore((state) => state.agents);
  const [query, setQueryState] = useState(initialQuery);
  const setQuery = (value: string) => { setQueryState(value); onQueryChange?.(value); };
  const [openState, setOpen] = useState(false);
  const open = inDialog || openState;
  const [rows, setRows] = useState<ArchiveResult[]>([]);
  const [total, setTotal] = useState(0);
  const [mode, setMode] = useState("full_text");
  const [loading, setLoading] = useState(false);
  const [error, setError] = useState("");
  const [selected, setSelected] = useState(0);
  const [attempt, setAttempt] = useState(0);
  const request = useRef<AbortController | null>(null);
  const generation = useRef(0);
  const input = useRef<HTMLInputElement>(null);
  const popup = useRef<HTMLDivElement>(null);
  useLayoutEffect(() => {
    popup.current?.querySelector<HTMLElement>(`#project-chat-result-${selected}`)?.scrollIntoView?.({ block: "nearest" });
  }, [open, selected, rows]);
  const load = async (append = false) => {
    request.current?.abort();
    const controller = new AbortController();
    request.current = controller;
    const token = ++generation.current;
    setLoading(true);
    setError("");
    try {
      let page = await searchArchiveProject(project, query.trim(), 20, append ? rows.length : 0, controller.signal, "project_search");
      let next = page.results ?? [];
      if (append) {
        // A small boundary probe detects ranking/lifecycle shifts even when the new page has no duplicates.
        const boundary = await searchArchiveProject(project, query.trim(), 1, Math.max(0, rows.length - 1), controller.signal, "project_search");
        const known = new Set(rows.map((row) => row.agent_id));
        const boundaryChanged = boundary.results?.[0]?.agent_id !== rows[rows.length - 1]?.agent_id;
        const incoming = next;
        if (boundaryChanged || incoming.some((row) => known.has(row.agent_id))) {
          page = await searchArchiveProject(project, query.trim(), 20, 0, controller.signal, "project_search");
          next = page.results ?? [];
        } else next = [...rows, ...incoming];
      }
      if (controller.signal.aborted || token !== generation.current) return;
      setRows(next);
      setTotal(page.total);
      setMode(page.search_mode);
      if (!append) setSelected(0);
    } catch (cause) {
      if (!controller.signal.aborted && token === generation.current) setError(cause instanceof Error ? cause.message : "Search failed");
    } finally {
      if (!controller.signal.aborted && token === generation.current) setLoading(false);
    }
  };
  useEffect(() => {
    request.current?.abort();
    ++generation.current;
    setRows([]);
    setError("");
    setLoading(Boolean(query.trim()));
    if (!query.trim()) return;
    const timer = setTimeout(() => void load(), 250);
    return () => { clearTimeout(timer); request.current?.abort(); ++generation.current; };
  }, [query, project, attempt]);
  const choose = (row: ArchiveResult) => { onChoose?.(); navigate(searchResultPath(row)); };
  return <div className={`project-chat-search${inDialog ? " project-chat-search-dialog" : ""}`} onBlur={(event) => { if (!event.currentTarget.contains(event.relatedTarget)) setOpen(false); }}>
    <input ref={input} type="search" aria-label="Search chats" autoFocus={inDialog} placeholder="Search chats…" value={query}
      role="combobox" aria-expanded={open && Boolean(query.trim())} aria-controls="project-chat-results" aria-autocomplete="list"
      aria-activedescendant={open && rows[selected] ? `project-chat-result-${selected}` : undefined}
      onFocus={() => setOpen(true)} onChange={(event) => { setQuery(event.target.value); setOpen(true); }}
      onKeyDown={(event) => {
        if (event.key === "Escape" && !inDialog) { setOpen(false); event.stopPropagation(); }
        if (event.key === "ArrowDown" || event.key === "ArrowUp") {
          event.preventDefault(); setOpen(true);
          setSelected((value) => rows.length ? (value + (event.key === "ArrowDown" ? 1 : -1) + rows.length) % rows.length : 0);
        }
        if (event.key === "Enter" && open && rows[selected]) { event.preventDefault(); choose(rows[selected]); }
      }} />
    {open && query.trim() && <div ref={popup} className="project-chat-popup">
      <p className="form-info">{mode === "metadata" ? "Session metadata only; transcript search unavailable in this build." : "Completed turns and saved annotations. All terms match within one turn or metadata record."}</p>
      {loading && <p role="status">Searching…</p>}
      {error && <p role="alert">{error} <button type="button" onClick={() => setAttempt((value) => value + 1)}>Retry</button></p>}
      {!loading && !error && !rows.length && <p role="status">No matching chats</p>}
      <ul id="project-chat-results" role="listbox" aria-label="Matching chats">
        {rows.map((row, index) => <li key={row.agent_id} id={`project-chat-result-${index}`} role="option" aria-selected={selected === index}>
          <button type="button" className="project-chat-result" onFocus={() => setSelected(index)} onClick={() => choose(row)}>
            <strong>{row.name}{agents[row.agent_id]?.side_chat?.active && " · Side Chat"}</strong><span>{row.archived ? "Archived" : row.active ? "Running" : "Stopped"}</span>
            {row.snippet && <span className="project-chat-excerpt">{row.snippet}</span>}
            {row.location_status === "metadata_only" && <span className="project-chat-excerpt">Metadata match</span>}
            {row.location_status === "unavailable" && <span className="project-chat-excerpt">Matching passage unavailable · Open chat</span>}
          </button>
        </li>)}
      </ul>
      {rows.length < total && <button type="button" disabled={loading} onClick={() => void load(true)}>Load more</button>}
    </div>}
  </div>;
}
