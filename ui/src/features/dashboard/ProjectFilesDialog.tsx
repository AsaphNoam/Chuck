import { useCallback, useEffect, useMemo, useRef, useState, type KeyboardEvent, type MouseEvent } from "react";
import * as Dialog from "@radix-ui/react-dialog";
import { getProjectResourceFile, getProjectResourceFiles, revealProjectFileInFinder, type ApiError, type ResourceCatalog, type ResourceEntry } from "../../api/projectFiles";
import { FileViewerView, useFileReader } from "../../components/chat/FileViewer";
import { MenuPortalContext, PointerContextMenu, type PointerMenuState } from "../../components/ui/PointerContextMenu";
import type { FileLink } from "../../components/chat/renderers/filePath";
import { fileActions, isHtmlPath } from "../../lib/linkActions";
import { openProjectFileTab } from "../../lib/projectFileTab";
import { RevealInFinderScope, useRevealSupported } from "../../lib/revealInFinder";
import { useSurfaceFailure } from "../../lib/surfaceFailure";

// The project Files dialog owns browse and preview for one project's shared
// folder (FS-11.R11–R16, TS-08.R172/R173). List context lives only here.

const TYPE_LABELS: Record<string, string> = {
  md: "Markdown (.md)", markdown: "Markdown (.markdown)", ts: "TS", tsx: "TSX", js: "JS", jsx: "JSX", json: "JSON",
  csv: "CSV", html: "HTML (.html)", htm: "HTML (.htm)", txt: "Text", py: "Python", go: "Go", sh: "Shell",
  yaml: "YAML (.yaml)", yml: "YAML (.yml)", png: "PNG", jpg: "JPEG (.jpg)", jpeg: "JPEG (.jpeg)", gif: "GIF", webp: "WebP", svg: "SVG",
};
const NO_EXTENSION = "";

/** The type key of a name: its lower-case extension, or "" (a leading dot alone is not one). */
export function fileType(name: string): string {
  const dot = name.lastIndexOf(".");
  return dot > 0 ? name.slice(dot + 1).toLowerCase() : NO_EXTENSION;
}
const typeLabel = (type: string) => type === NO_EXTENSION ? "No extension" : TYPE_LABELS[type] ?? type.toUpperCase();
const parentOf = (path: string) => path.includes("/") ? path.slice(0, path.lastIndexOf("/")) : "";
const inFolder = (path: string, folder: string) => folder === "" || path.startsWith(`${folder}/`);
const formatTime = (value: string | null) => value ? new Date(value).toLocaleString(undefined, { dateStyle: "medium", timeStyle: "short" }) : "—";

type CatalogState =
  | { status: "loading" }
  | { status: "error"; error: ApiError }
  | { status: "loaded"; catalog: ResourceCatalog };

const errorText = (error: ApiError) => error.code === "resource_scan_busy"
  ? "Other file lists are being read right now. Try again in a moment."
  : error.message || "The file list could not be read.";

export function ProjectFilesDialog({ projectId, title, resourceDir, onClose, returnFocus }: {
  projectId: string;
  title: string;
  resourceDir: string;
  onClose: () => void;
  /** Close and Escape return focus here, the dashboard's Files button (FS-11.R13). */
  returnFocus?: React.RefObject<HTMLElement>;
}) {
  // Row-menu failures show inside the dialog, which covers the desktop toast; one
  // that lands after the dialog closes goes to the toast (FS-11.R16, FS-03.R138, INV §8).
  const { failure: menuFailure, report: reportMenuFailure, clear: clearMenuFailure } = useSurfaceFailure();
  const revealSupported = useRevealSupported();
  const [content, setContent] = useState<HTMLDivElement | null>(null);
  const [state, setState] = useState<CatalogState>({ status: "loading" });
  const [folder, setFolder] = useState("");
  const [query, setQuery] = useState("");
  const [types, setTypes] = useState<string[]>([]);
  const [preview, setPreview] = useState<FileLink | null>(null);
  const [menu, setMenu] = useState<PointerMenuState | null>(null);
  const [lastRow, setLastRow] = useState<string | null>(null);
  const searchRef = useRef<HTMLInputElement>(null);
  const scrollRef = useRef<HTMLDivElement>(null);
  const savedScroll = useRef(0);
  const request = useRef(0);
  // The scope of the latest catalog request, kept through loading and failure
  // so Refresh and Retry repeat it and a folder change knows what is in flight.
  const [scope, setScope] = useState("");

  // One catalog per open or Refresh. A response is fenced by request number, so
  // a superseded or post-close read never replaces the list (TS-08.R172). A
  // broad catalog that hit a limit lets a chosen folder read its own catalog.
  const load = useCallback((next: string) => {
    const id = ++request.current;
    setScope(next);
    setState({ status: "loading" });
    getProjectResourceFiles(projectId, next).then(
      (catalog) => { if (request.current === id) setState({ status: "loaded", catalog }); },
      (error: ApiError) => { if (request.current === id) setState({ status: "error", error }); },
    );
  }, [projectId]);
  useEffect(() => { load(""); return () => { request.current++; }; }, [load]);

  const catalog = state.status === "loaded" ? state.catalog : null;
  const folders = useMemo(() => (catalog?.entries ?? []).filter((entry) => entry.kind === "directory").map((entry) => entry.path).sort(), [catalog]);
  const scoped = useMemo(() => (catalog?.entries ?? []).filter((entry) => entry.kind !== "directory" && inFolder(entry.path, folder)), [catalog, folder]);
  const knownTypes = useMemo(() => [...new Set(scoped.map((entry) => fileType(entry.name)))].sort((a, b) => typeLabel(a).localeCompare(typeLabel(b))), [scoped]);
  const needle = query.trim().toLowerCase();
  const rows = useMemo(() => scoped.filter((entry) =>
    (types.length === 0 || types.includes(fileType(entry.name)))
    && (needle === "" || entry.path.toLowerCase().includes(needle)),
  ), [scoped, types, needle]);
  const folderMissing = folder !== "" && catalog !== null && catalog.folder === "" && !folders.includes(folder);

  // Only a complete, loaded root catalog narrows a folder locally; any other
  // state requests the chosen scope, so a pending or failed read never leaves
  // the table showing a different scope than the selector (TS-08.R172).
  const chooseFolder = (next: string) => {
    setFolder(next);
    const rootComplete = scope === "" && catalog !== null && !catalog.partial;
    if (next === "" ? scope !== "" : !rootComplete) load(next);
  };
  const refresh = () => load(scope);
  const showAll = () => { setFolder(""); load(""); };

  const openPreview = (entry: ResourceEntry) => {
    if (entry.kind !== "file") return;
    savedScroll.current = scrollRef.current?.scrollTop ?? 0;
    setLastRow(entry.path);
    setMenu(null);
    setPreview({ path: entry.path });
  };
  const backToFiles = () => setPreview(null);
  // Back to files restores scroll and focus to the selected row, or to search
  // when that row has disappeared (FS-11.R13).
  useEffect(() => {
    if (preview) return;
    if (scrollRef.current) scrollRef.current.scrollTop = savedScroll.current;
    const row = lastRow ? content?.querySelector<HTMLElement>(`tr[data-path="${CSS.escape(lastRow)}"]`) : null;
    (row ?? searchRef.current)?.focus();
  }, [preview]); // eslint-disable-line react-hooks/exhaustive-deps

  // Copy path is absolute; reveal and the HTML tab take the root-relative path
  // within this project's scope (FS-11.R16, TS-08.R173).
  const actionsFor = (entry: ResourceEntry) => fileActions(reportMenuFailure, {
    path: entry.path,
    copyPath: `${resourceDir}/${entry.path}`,
    open: entry.kind === "file" && isHtmlPath(entry.name) ? { label: "Open in new tab", run: (path) => openProjectFileTab(projectId, path) } : undefined,
    reveal: revealSupported && entry.kind === "file" ? (path) => revealProjectFileInFinder(projectId, path) : undefined,
  });
  const openMenu = (entry: ResourceEntry, x: number, y: number, returnFocus?: HTMLElement) => setMenu({ x, y, actions: actionsFor(entry), returnFocus });
  const rowKey = (event: KeyboardEvent<HTMLTableRowElement>, entry: ResourceEntry) => {
    if (event.key === "Enter" || event.key === " ") { event.preventDefault(); openPreview(entry); }
    else if (event.key === "ContextMenu" || (event.shiftKey && event.key === "F10")) {
      event.preventDefault();
      const box = event.currentTarget.getBoundingClientRect();
      openMenu(entry, box.left + 24, box.bottom, event.currentTarget);
    }
  };
  const searchKey = (event: KeyboardEvent<HTMLInputElement>) => {
    if (event.key === "Backspace" && query === "" && types.length > 0) setTypes(types.slice(0, -1));
  };

  return (
    <Dialog.Root open onOpenChange={(open) => { if (!open) onClose(); }}>
      <Dialog.Portal>
        <Dialog.Overlay className="dialog-overlay" data-ui="dialog" data-slot="overlay" />
        <Dialog.Content
          ref={setContent}
          className="dialog-content project-files"
          data-ui="dialog"
          data-slot="content"
          data-variant="default"
          aria-describedby={undefined}
          onOpenAutoFocus={(event) => { event.preventDefault(); searchRef.current?.focus(); }}
          onCloseAutoFocus={(event) => { event.preventDefault(); returnFocus?.current?.focus(); }}
          // Escape closes an open menu first, the row menu or the preview's own (FS-11.R13).
          onEscapeKeyDown={(event) => { if (content?.querySelector(".context-menu")) event.preventDefault(); }}
        >
          <header className="project-files-header">
            <Dialog.Title data-slot="title">Files · {title}</Dialog.Title>
            <Dialog.Close asChild><button type="button" className="ad-button-secondary">Close</button></Dialog.Close>
          </header>
          {/* Above both list and preview, so a reveal that fails late still shows. */}
          {menuFailure && (
            <p className="file-viewer-error file-viewer-menu-failure" role="alert">
              {menuFailure.title}: {menuFailure.body} <button type="button" className="ad-button-secondary" onClick={clearMenuFailure}>Dismiss</button>
            </p>
          )}
          <MenuPortalContext.Provider value={content}>
            {preview && <ProjectFilePreview key={projectId} projectId={projectId} link={preview} onBack={backToFiles} onOpenFile={setPreview} />}
            <div className="project-files-browser" hidden={preview !== null}>
              <div className="project-files-controls">
                <label className="project-files-folder">
                  <span className="ad-visually-hidden">Folder</span>
                  <select value={folder} onChange={(event) => chooseFolder(event.target.value)}>
                    <option value="">All folders</option>
                    {folder !== "" && !folders.includes(folder) && <option value={folder}>{folder}</option>}
                    {folders.map((path) => <option key={path} value={path}>{path}</option>)}
                  </select>
                </label>
                <div className="project-files-search" onClick={(event) => { if (event.target === event.currentTarget) searchRef.current?.focus(); }}>
                  {types.map((type) => (
                    <button key={type} type="button" className="project-files-badge" aria-label={`Remove ${typeLabel(type)} filter`} onClick={(event) => { event.stopPropagation(); setTypes(types.filter((t) => t !== type)); searchRef.current?.focus(); }}>
                      {typeLabel(type)} <span aria-hidden="true">×</span>
                    </button>
                  ))}
                  <input ref={searchRef} type="search" aria-label="Search files" placeholder="Search files" value={query} onChange={(event) => setQuery(event.target.value)} onKeyDown={searchKey} />
                  <select aria-label="Add a file type filter" value="__" onChange={(event) => { if (event.target.value !== "__") setTypes([...types, event.target.value]); }}>
                    <option value="__">Type</option>
                    {knownTypes.filter((type) => !types.includes(type)).map((type) => <option key={type || "none"} value={type}>{typeLabel(type)}</option>)}
                  </select>
                </div>
                <button type="button" className="ad-button-secondary" onClick={refresh}>Refresh</button>
              </div>
              <CatalogBody
                state={state}
                folderMissing={folderMissing}
                filtered={needle !== "" || types.length > 0}
                folder={folder}
                rows={rows}
                scrollRef={scrollRef}
                onRetry={refresh}
                onShowAll={showAll}
                onOpen={openPreview}
                onMenu={(entry, event) => {
                  event.preventDefault();
                  // The keyboard menu's own contextmenu echo keeps its focus target.
                  if (menu?.returnFocus && menu.returnFocus === event.currentTarget) return;
                  openMenu(entry, event.clientX, event.clientY);
                }}
                onRowKey={rowKey}
              />
            </div>
            <PointerContextMenu menu={menu} onClose={() => setMenu(null)} />
          </MenuPortalContext.Provider>
        </Dialog.Content>
      </Dialog.Portal>
    </Dialog.Root>
  );
}

function CatalogBody({ state, folderMissing, filtered, folder, rows, scrollRef, onRetry, onShowAll, onOpen, onMenu, onRowKey }: {
  state: CatalogState;
  folderMissing: boolean;
  filtered: boolean;
  folder: string;
  rows: ResourceEntry[];
  scrollRef: React.RefObject<HTMLDivElement>;
  onRetry: () => void;
  onShowAll: () => void;
  onOpen: (entry: ResourceEntry) => void;
  onMenu: (entry: ResourceEntry, event: MouseEvent) => void;
  onRowKey: (event: KeyboardEvent<HTMLTableRowElement>, entry: ResourceEntry) => void;
}) {
  if (state.status === "loading") return <p className="project-files-state" role="status">Reading files…</p>;
  if (state.status === "error" && state.error.code === "not_found" && folder !== "") return <FolderGone onShowAll={onShowAll} />;
  if (state.status === "error") {
    return (
      <div className="project-files-state" role="alert">
        <p>{errorText(state.error)}</p>
        <button type="button" onClick={onRetry}>Retry</button>
      </div>
    );
  }
  if (folderMissing) return <FolderGone onShowAll={onShowAll} />;
  const { catalog } = state;
  const empty = rows.length === 0;
  return (
    <>
      {catalog.partial && (
        <p className="project-files-note" role="status">
          {catalog.partial_reason === "limit"
            ? "This list is incomplete: the folder is too large to read at once. Choose a folder to narrow it."
            : "This list is incomplete: some entries could not be read."}
        </p>
      )}
      {empty ? (
        <p className="project-files-state" role="status">
          {filtered ? "No files match this search." : folder !== "" ? "This folder is empty." : "No shared files yet. Files agents save to this project's shared folder appear here."}
        </p>
      ) : (
        <div className="project-files-table-wrap" ref={scrollRef}>
          <table className="project-files-table">
            <thead>
              <tr><th scope="col">Name</th><th scope="col">Path</th><th scope="col">Last modified</th></tr>
            </thead>
            <tbody>
              {rows.map((entry) => (
                <tr
                  key={entry.path}
                  data-path={entry.path}
                  data-kind={entry.kind}
                  tabIndex={0}
                  aria-disabled={entry.kind !== "file" || undefined}
                  title={entry.kind === "file" ? entry.path : `${entry.path} — ${entry.kind === "symlink" ? "links are not followed" : "special entries cannot be previewed"}`}
                  onClick={() => onOpen(entry)}
                  onContextMenu={(event) => onMenu(entry, event)}
                  onKeyDown={(event) => onRowKey(event, entry)}
                >
                  <td className="project-files-name">
                    {entry.name}
                    {entry.kind !== "file" && <span className="project-files-kind">{entry.kind === "symlink" ? "link · unavailable" : "unavailable"}</span>}
                  </td>
                  <td className="project-files-path">{parentOf(entry.path) || "—"}</td>
                  <td className="project-files-time">{formatTime(entry.mod_time)}</td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      )}
    </>
  );
}

function FolderGone({ onShowAll }: { onShowAll: () => void }) {
  return (
    <div className="project-files-state" role="alert">
      <p>That folder no longer exists. It may have been moved or removed.</p>
      <button type="button" onClick={onShowAll}>Show all folders</button>
    </div>
  );
}

// The preview reuses the shared viewer with the project loader and no editing
// or annotation callbacks (TS-08.R173). Relative links resolve from the
// previewed file through the same loader; the server refuses any escape.
function ProjectFilePreview({ projectId, link, onBack, onOpenFile }: { projectId: string; link: FileLink; onBack: () => void; onOpenFile: (link: FileLink) => void }) {
  const loader = useCallback((path: string) => getProjectResourceFile(projectId, path), [projectId]);
  const reader = useFileReader({ agentId: "", link, load: loader });
  // The preview's Open in Finder uses the catalog row's project scope (FS-03.R119/R138).
  const revealSupported = useRevealSupported();
  const reveal = useMemo(() => revealSupported ? (path: string) => revealProjectFileInFinder(projectId, path) : undefined, [revealSupported, projectId]);
  return (
    <div className="project-files-preview">
      <RevealInFinderScope reveal={reveal}>
        <FileViewerView reader={reader} variant="focused" onClose={onBack} closeLabel="Back to files" onOpenFile={onOpenFile} />
      </RevealInFinderScope>
    </div>
  );
}
