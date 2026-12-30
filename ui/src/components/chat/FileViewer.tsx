import { memo, useEffect, useLayoutEffect, useMemo, useRef, useState, type MouseEvent, type ReactNode, type RefObject } from "react";
import { getFileContent, probeFileContent } from "../../api/client";
import type { FileContent, FileProbe } from "../../api/types";
import { useFileFreshness } from "../../features/fileTabs/useFileFreshness";
import { FileEditor } from "../../features/fileTabs/FileEditor";
import { confirmDraftLeave, draftPersistenceUnsafe, draftKey, getDraft, restoreDrafts, type DraftIdentity } from "../../features/fileTabs/drafts";
import { CodeBlock } from "./renderers/CodeBlock";
import { SanitizedMarkdown } from "./renderers/SanitizedMarkdown";
import type { FileLink } from "./renderers/filePath";
import type { AnnotationDraft } from "../../api/types";
import { clipAnnotationExcerpt } from "../../lib/annotations";
import { useRevealInFinder } from "../../lib/revealInFinder";
import { claimWebLink, isHtmlPath, pathActions, webLinkActions, type OpenInBrowser } from "../../lib/linkActions";
import { classifyFileLink } from "./renderers/filePath";
import { copyImage } from "../../lib/copyText";
import { useSurfaceFailure } from "../../lib/surfaceFailure";
import { PointerContextMenu, type PointerMenuState } from "../ui/PointerContextMenu";
import { HtmlPreview } from "./HtmlPreview";
import { CsvTable } from "./CsvTable";
import { CodeIcon, EyeIcon, IndentIcon, PencilIcon, TableIcon } from "../ui/icons";
import { isCsvPath, parseCsv, type CsvSort } from "../../lib/csv";
import { emptyAnchors, type Anchors, type DisplayMode, type ReadingAnchor, type TabView } from "../../features/fileTabs/model";
import { ReadDropped, type ReadKind } from "../../features/fileTabs/readLimiter";

// The read-only viewer for one open file (FS-03.R52). It holds no durable state:
// the surface's saved file tabs decide which file it shows (FS-03.R101–R103,
// `features/fileTabs`), so it is told which file to show and reports Close upward.

const MARKDOWN_LANGUAGES = new Set(["markdown"]);
// Keep even newline-only snapshots below browser layout limits.
const SOURCE_PAGE_LINES = 200_000;
const editRefusal = (reason?: string) => ({
  too_large: "Editing is limited to 2 MiB.",
  incomplete_text: "Only complete text files can be edited.",
  remote_read_only: "Phone previews are read-only.",
  symlink: "Symbolic links are read-only.", hard_link: "Hard-linked files are read-only.",
  not_owned: "The server account does not own this file.", not_writable: "This file is not writable.",
  unsupported_metadata: "This file's access metadata cannot be safely preserved.",
  parent_not_writable: "The file's folder is not writable.",
} as Record<string, string>)[reason ?? ""] ?? "This file cannot be safely edited.";

const CSV_NOTES = {
  truncated: "Showing Source: this file is larger than the viewer reads, so it cannot be shown as a table.",
  malformed: "Showing Source: this CSV has invalid quoting or rows of different widths, so it cannot be shown as a table.",
  "too-large": "Showing Source: this CSV is too large to show as a table.",
  cited: "Showing the cited source line; open this file without a line citation to see the table.",
} as const;

type ViewState =
  | { status: "loading" }
  | { status: "error"; reason: string }
  | { status: "loaded"; file: FileContent; readAt: Date };

export type FileReader = ReturnType<typeof useFileReader>;

/**
 * useFileReader owns one open file's read, display mode and reading positions.
 * The agent workspace keeps it mounted while the same view moves between the
 * adjacent column and Focus file, so a layout change never reads the file
 * again (TS-08.R127). A null link closes the file and drops its snapshot.
 *
 * A file tab's reader starts from its saved view, reports view changes back to
 * the saved tab, and reads through its owner's limiter (TS-08.R142/R144).
 * `jump` changes when the tab is reopened at a citation, which then wins over
 * the saved position once.
 */
export function useFileReader({ agentId, link, load, probe, editor, selected = true, onPathResolved, initialView, jump = 0, onViewChange, schedule, cancelPending }: {
  agentId: string;
  link: FileLink | null;
  load?: (path: string) => Promise<FileContent>;
  probe?: (path: string) => Promise<FileProbe>;
  selected?: boolean;
  editor?: { identity: DraftIdentity; save: (baseRevision: string, content: string) => Promise<FileContent> };
  onPathResolved?: (path: string) => void;
  initialView?: TabView;
  jump?: number;
  onViewChange?: (view: TabView) => void;
  schedule?: <T>(kind: ReadKind, start: () => Promise<T>) => Promise<T>;
  cancelPending?: () => void;
}) {
  const [view, setView] = useState<ViewState>({ status: "loading" });
  // A file-menu failure belongs to the open file, not one presentation of it, so a
  // copy that fails after the view moves between chat and Focus file still shows
  // (FS-03.R138, INV §8).
  const { failure: menuFailure, report: reportMenuFailure, clear: clearMenuFailure } = useSurfaceFailure();
  useEffect(() => { clearMenuFailure(); }, [link?.path, clearMenuFailure]);
  const [rendered, setRenderedState] = useState(initialView?.rendered ?? true);
  const [reloadKey, setReloadKey] = useState(0);
  // A tab's read that its limiter dropped before it started; it reads again
  // when the tab is next selected.
  const [dropped, setDropped] = useState(false);
  const [selectionActive, setSelectionActive] = useState(false);
  const [editing, setEditing] = useState(false);
  const [readError, setReadError] = useState<string | null>(null);
  const [reading, setReading] = useState(false);
  // Per-read request token: opening another file, switching agents, closing, or
  // reloading must not be overwritten by a slower earlier read landing
  // afterwards — the same guard FilesTab/CommandsTab already carry (TS-08.R57, INV §1).
  const readToken = useRef(0);
  const loadRef = useRef(load);
  loadRef.current = load;
  const resolvedRef = useRef(onPathResolved);
  resolvedRef.current = onPathResolved;
  const viewChangeRef = useRef(onViewChange);
  viewChangeRef.current = onViewChange;
  const scheduleRef = useRef(schedule);
  scheduleRef.current = schedule;
  // One position per display mode for the current file, and a cited line still
  // waiting to be shown (FS-03.R95).
  const positions = useRef<Anchors>(initialView ? { ...initialView.anchors } : emptyAnchors());
  const pendingLine = useRef<number | null>(initialView && jump > 0 ? link?.line ?? null : null);
  const seenJump = useRef(jump);
  if (jump !== seenJump.current) {
    seenJump.current = jump;
    if (link?.line) pendingLine.current = link.line;
  }

  // The server returns the normalized path it actually read. Publishing that
  // spelling back to the route makes header, URL, reload, and annotation anchors
  // name the same file (FS-03.R64); the matching route change is not a new read.
  const republished = useRef<string | null>(null);
  const path = link?.path ?? null;
  const line = link?.line ?? null;
  // Tracked during render so the view's layout effect already sees them: a
  // different file starts at its top, and a newly cited line takes priority
  // over any stored position. Republishing the same file's spelling is neither.
  // The previous file's snapshot is dropped in the same render, so neither the
  // cited line nor a scroll is ever applied to the file being replaced.
  // A tab's reader begins already showing its own file, so its saved position
  // is not mistaken for a previous file's.
  const seen = useRef<{ path: string | null; line: number | null }>(initialView ? { path, line } : { path: null, line: null });
  if (path !== seen.current.path && path !== republished.current) {
    positions.current = emptyAnchors();
    pendingLine.current = line;
    if (view.status !== "loading") setView({ status: "loading" });
  } else if (line !== seen.current.line && line !== null) {
    pendingLine.current = line;
  }
  seen.current = { path, line };

  // Content is read when the file is opened and when Reload is chosen. There is
  // deliberately no watching and no polling, so the panel keeps showing the text
  // it read until someone reloads it (FS-03.R52). Reload keeps the reader's
  // place and clamps it to the new snapshot.
  useEffect(() => {
    if (path === null) {
      readToken.current += 1;
      republished.current = null;
      setView({ status: "loading" });
      return;
    }
    if (republished.current === path) {
      republished.current = null;
      return;
    }
    republished.current = null;
    const token = ++readToken.current;
    setReadError(null);
    setReading(true);
    setView((previous) => previous.status === "loaded" ? previous : { status: "loading" });
    setDropped(false);
    const start = () => (loadRef.current ? loadRef.current(path) : getFileContent(agentId, path));
    (scheduleRef.current ? scheduleRef.current(reloadKey > 0 ? "reload" : "open", start) : start())
      .then((file) => {
        if (readToken.current !== token) return;
        setReading(false);
        setView({ status: "loaded", file, readAt: new Date() });
        if (file.path !== path && resolvedRef.current) {
          republished.current = file.path;
          resolvedRef.current(file.path);
        }
      })
      .catch((error: unknown) => {
        if (readToken.current !== token) return;
        setReading(false);
        if (!(error instanceof ReadDropped)) setReadError(error instanceof Error ? error.message : "That file could not be read.");
        if (error instanceof ReadDropped) setDropped(true);
        else setView((previous) => previous.status === "loaded" ? previous : { status: "error", reason: error instanceof Error ? error.message : "That file could not be read." });
      });
  }, [agentId, path, reloadKey]);
  // An unmounted reader's late reply must not report a path for a closed tab.
  useEffect(() => () => { readToken.current += 1; }, []);

  const apply = (file: FileContent) => { setReadError(null); setView({ status: "loaded", file, readAt: new Date() }); };
  const read = () => loadRef.current ? loadRef.current(path!) : getFileContent(agentId, path!);
  const freshness = useFileFreshness({
    identity: `${agentId}:${path}`, selected: selected && path !== null,
    snapshot: view.status === "loaded" ? view.file : null,
    probe: path !== null && (probe || !load) ? () => {
      const start = () => probe ? probe(path) : probeFileContent(agentId, path);
      return scheduleRef.current ? scheduleRef.current("open", start) : start();
    } : undefined,
    read: () => scheduleRef.current ? scheduleRef.current("open", read) : read(),
    apply, blocked: selectionActive || editing, retry: reloadKey, cancelPending,
  });

  const setRendered = (next: boolean) => {
    setRenderedState(next);
    viewChangeRef.current?.({ rendered: next, anchors: positions.current });
  };
  return {
    link,
    view,
    menuFailure,
    reportMenuFailure,
    clearMenuFailure,
    rendered,
    // Freshness follows only a probed snapshot with a revision; anything else is
    // refreshed by an explicit Reload (FS-03.R139).
    freshness: { ...freshness, changing: freshness.changing || reading, stale: readError || freshness.stale, followed: path !== null && Boolean(probe || !load) && view.status === "loaded" && Boolean(view.file.observed_revision) },
    editing,
    editor,
    setEditing,
    cancelEdit: () => { setEditing(false); setReloadKey((key) => key + 1); },
    setSelectionActive,
    apply,
    read: () => scheduleRef.current ? scheduleRef.current("reload", read) : read(),
    setRendered,
    // A Reload already reading is the same request (TS-08.R144).
    reload: () => { if (!editing && !reading && (view.status !== "loading" || dropped)) setReloadKey((key) => key + 1); },
    dropped,
    positions,
    pendingLine,
    jump,
    positionsChanged: () => viewChangeRef.current?.({ rendered, anchors: positions.current }),
  };
}

export function FileViewer({ agentId, link, onClose, onOpenFile, onPathResolved, onSelectionMenu, onOpenInBrowser, load, showReload = true, closeIcon = false, pathScoped = true }: {
  showReload?: boolean;
  /** False when `link.path` is only a display name, such as an uploaded copy's
   *  file name: no action may then treat it, or a path resolved from it, as a
   *  file in the agent's workspace (FS-03.R82/R119). */
  pathScoped?: boolean;
  closeIcon?: boolean;
  agentId: string;
  link: FileLink;
  /** Reads the file from another retained context, such as a Think Tank
   *  participant source; agentId then names that context (TS-14.R12). */
  load?: (path: string) => Promise<FileContent>;
  onClose: () => void;
  onOpenFile?: (link: FileLink) => void;
  onPathResolved?: (path: string) => void;
  onOpenInBrowser?: OpenInBrowser;
  onSelectionMenu?: (selection: { x: number; y: number; text: string; draft: AnnotationDraft; link?: string }) => void;
}) {
  const reader = useFileReader({ agentId, link, load, onPathResolved });
  return <FileViewerView reader={reader} onClose={onClose} onOpenFile={onOpenFile} onSelectionMenu={onSelectionMenu} onOpenInBrowser={onOpenInBrowser} showReload={showReload} closeIcon={closeIcon} pathScoped={pathScoped} />;
}

/** The one reader view. The agent workspace shows it docked beside the
 *  conversation or inside Focus file; the room shows it alone. */
export function FileViewerView({ reader, variant, onClose, closeLabel = "Close", leading, nameOnly = false, onOpenFile, onSelectionMenu, onAnnotateSelection, onOpenInBrowser: scopedOpenInBrowser, actions, tabs, mobile = false, showReload = true, closeIcon = false, pathScoped = true }: {
  showReload?: boolean;
  pathScoped?: boolean;
  closeIcon?: boolean;
  mobile?: boolean;
  reader: FileReader;
  variant?: "docked" | "focused";
  /** Omitted where the surrounding surface owns closing, as on the phone. */
  onClose?: () => void;
  closeLabel?: string;
  /** A control before the file's title, such as the project window's Back to files. */
  leading?: ReactNode;
  /** Titles the file by name; its path stays in the tooltip. */
  nameOnly?: boolean;
  onOpenFile?: (link: FileLink) => void;
  onOpenInBrowser?: OpenInBrowser;
  onSelectionMenu?: (selection: { x: number; y: number; text: string; draft: AnnotationDraft; link?: string }) => void;
  /** An explicit Annotate selection action for touch and keyboard (FS-13.R28). */
  onAnnotateSelection?: (draft: AnnotationDraft) => void;
  /** Presentation controls placed before Close, such as Focus file. */
  actions?: ReactNode;
  /** The owner's file-tab strip, above the open file's header. */
  tabs?: ReactNode;
}) {
  const { view, rendered, setRendered, positions } = reader;
  const link = reader.link as FileLink;
  const bodyRef = useRef<HTMLDivElement>(null);
  const [menu, setMenu] = useState<PointerMenuState | null>(null);
  // Menu failures show inside the viewer: a toast is hidden behind a modal
  // reader and the phone has no toast area (FS-03.R138, INV §8).
  const { menuFailure, reportMenuFailure, clearMenuFailure } = reader;
  const scopedReveal = useRevealInFinder();
  const revealInFinder = pathScoped ? scopedReveal : undefined;
  const onOpenInBrowser = pathScoped ? scopedOpenInBrowser : undefined;
  const editorIdentity = reader.editor?.identity;
  const recoveredDraft = editorIdentity ? getDraft(editorIdentity) : undefined;
  const editInitial: FileContent | undefined = view.status === "loaded" ? view.file : recoveredDraft ? {
    agent_id: editorIdentity!.owner, path: recoveredDraft.path, content: recoveredDraft.text,
    revision: recoveredDraft.baseRevision, size: new TextEncoder().encode(recoveredDraft.text).length,
    mod_time: "", line_count: 0, language: "text", truncated: false,
  } : undefined;
  useEffect(() => {
    let active = true;
    if (editorIdentity) void restoreDrafts().then(() => {
      if (active && getDraft(editorIdentity)) reader.setEditing(true);
    });
    return () => { active = false; };
  }, [editorIdentity?.owner, editorIdentity?.source, editorIdentity?.path]);
  useEffect(() => {
    const changed = () => {
      const selection = window.getSelection();
      reader.setSelectionActive(Boolean(selection && !selection.isCollapsed && bodyRef.current?.contains(selection.anchorNode)));
    };
    document.addEventListener("selectionchange", changed);
    return () => { document.removeEventListener("selectionchange", changed); reader.setSelectionActive(false); };
  }, [reader.setSelectionActive]);

  const shownPath = view.status === "loaded" ? view.file.path : link.path;
  const isMarkdown = view.status === "loaded" && MARKDOWN_LANGUAGES.has(view.file.language);
  const isHtml = view.status === "loaded" && isHtmlPath(view.file.path);
  const largeFile = view.status === "loaded" && view.file.size > 512 * 1024;
  const canPreviewHtml = isHtml && view.status === "loaded" && !view.file.truncated;
  const formattedJSON = useMemo(() => {
    if (view.status !== "loaded" || view.file.language !== "json" || view.file.truncated) return null;
    if (view.file.content.length > 2 * 1024 * 1024) return null;
    try { return formatJSON(view.file.content); }
    catch { return null; }
  }, [view]);
  // CSV rows are derived once per complete snapshot (TS-08.R174).
  const csv = useMemo(() => {
    // An empty file is plain Source with no note: there is nothing to tabulate.
    if (view.status !== "loaded" || view.file.image || !isCsvPath(view.file.path) || view.file.content.replace(/^﻿/, "") === "") return null;
    return view.file.truncated ? { ok: false as const, reason: "truncated" as const } : parseCsv(view.file.content);
  }, [view]);
  const csvTable = csv?.ok ? csv : null;
  const [csvSortState, setCsvSortState] = useState<{ path: string; sort: CsvSort | null }>({ path: shownPath, sort: null });
  const [csvHeaderState, setCsvHeaderState] = useState<{ path: string; enabled: boolean }>();
  const csvSort = csvTable && csvSortState.path === shownPath && csvSortState.sort && csvSortState.sort.column < csvTable.columns ? csvSortState.sort : null;
  // A source citation always wins over the presentation preference.
  const showFormatted = formattedJSON !== null && rendered && link.line === undefined;
  const showRendered = isMarkdown && rendered;
  const showHtml = canPreviewHtml && rendered && link.line === undefined;
  const showTable = csvTable !== null && rendered && link.line === undefined;
  const csvNote = csv && !csv.ok ? CSV_NOTES[csv.reason] : csvTable && link.line !== undefined ? CSV_NOTES.cited : null;
  const formLabel = isMarkdown || isHtml ? "Rendered" : csvTable ? "Table" : "Formatted";
  const formDisabled = !isMarkdown && link.line !== undefined;
  const formTooltip = formDisabled ? `${formLabel} — Showing the cited source line. To switch modes, open this file without a line citation.` : formLabel;
  const mode: DisplayMode = showRendered ? "rendered" : showFormatted || showTable ? "formatted" : "source";
  const source = view.status === "loaded" && largeFile && mode === "source" && !showHtml && !view.file.image && !reader.editing ? view.file : null;
  const sourceOffsets = useMemo(() => source && source.line_count > SOURCE_PAGE_LINES ? sourcePageOffsets(source.content) : null, [source]);
  const [, setSourceNavigation] = useState(0);
  const citedLine = reader.pendingLine.current;
  const sourceLine = citedLine === null ? positions.current.source?.key ?? 1 : citedLine <= (source?.line_count ?? 0) ? citedLine : 1;
  const sourcePage = sourceOffsets ? Math.min(sourceOffsets.length - 2, Math.floor((sourceLine - 1) / SOURCE_PAGE_LINES)) : 0;
  const firstSourceLine = sourcePage * SOURCE_PAGE_LINES + 1;
  const lastSourceLine = Math.min(source?.line_count ?? 0, firstSourceLine + SOURCE_PAGE_LINES - 1);
  const changeSourcePage = (page: number) => {
    if (!sourceOffsets || page < 0 || page >= sourceOffsets.length - 1 || page === sourcePage) return;
    setMenu(null);
    positions.current.source = { key: page * SOURCE_PAGE_LINES + 1, offset: 0 };
    reader.positionsChanged();
    setSourceNavigation((version) => version + 1);
  };
  useReadingPosition(bodyRef, reader, mode, !showHtml && !reader.editing, firstSourceLine);

  // The one mapping from a selection to a file draft, for the context menu and
  // the touch action alike (TS-08.R133): Source captures its line range,
  // Rendered only the path (FS-13.R25).
  const currentSelection = () => !reader.editing && view.status === "loaded" && !view.file.image && !showFormatted && !showHtml && !showTable ? selectionDraft(bodyRef.current, view.file.path, showRendered) : null;

  // The loaded file's own path is literal; only a claimed link is parsed (FS-03.R119).
  // An unscoped reader offers only a web link's own actions.
  const openFileMenu = (x: number, y: number, link?: string) => {
    const actions = !pathScoped ? (link && !classifyFileLink(link) ? webLinkActions(link, reportMenuFailure) : [])
      : link ? webLinkActions(link, reportMenuFailure, onOpenInBrowser, revealInFinder)
      : pathActions(shownPath, reportMenuFailure, onOpenInBrowser, revealInFinder);
    if (actions.length) setMenu({ x, y, actions });
  };
  const fileMenu = pathScoped && (isHtml || revealInFinder);
  useEffect(() => { setMenu(null); }, [shownPath, view.status, rendered]);

  const openSelectionMenu = (event: MouseEvent<HTMLDivElement>) => {
    const selected = currentSelection();
    const image = view.status === "loaded" ? view.file.image : undefined;
    if (image && (event.target as HTMLElement).closest?.(".file-viewer-image")) {
      // A displayed image adds Copy image ahead of the file actions (FS-03.R138).
      event.preventDefault();
      setMenu({ x: event.clientX, y: event.clientY, actions: [
        { label: "Copy image", select: () => { clearMenuFailure(); void copyImage(imageBlob(image), reportMenuFailure); } },
        ...(pathScoped ? pathActions(shownPath, reportMenuFailure, onOpenInBrowser, revealInFinder) : []),
      ] });
    } else if (selected && onSelectionMenu) {
      event.preventDefault();
      onSelectionMenu({ x: event.clientX, y: event.clientY, text: selected.text, draft: selected.draft, link: claimWebLink(event) ?? (isHtml ? shownPath : undefined) });
    } else {
      // A right-click on a rendered link is claimed here, so the one menu that
      // opens acts on the linked file, not the file being read (FS-03.R119, INV §2),
      // and its failures show inside this reader (FS-03.R138, INV §8).
      const claimed = claimWebLink(event);
      if (!fileMenu && !claimed) return;
      event.preventDefault();
      openFileMenu(event.clientX, event.clientY, claimed);
    }
  };

  // A tap can collapse the selection before click, so it is read on press.
  const pressed = useRef<AnnotationDraft | null>(null);
  const [selectionHint, setSelectionHint] = useState(false);
  const annotateSelection = () => {
    const draft = pressed.current ?? currentSelection()?.draft ?? null;
    pressed.current = null;
    setSelectionHint(!draft);
    if (draft) onAnnotateSelection?.(draft);
  };

  return (
    <aside className="file-viewer" data-ui="file-viewer" data-state={view.status} data-variant={variant} aria-label="Open file">
      {!mobile && tabs}
      <header className="file-viewer-header" data-slot="header">
        {mobile && <button type="button" onClick={onClose} aria-label={closeLabel}>‹ Back</button>}
        {leading}
        <span className="file-viewer-path" title={shownPath} onContextMenu={fileMenu ? (event) => { event.preventDefault(); openFileMenu(event.clientX, event.clientY); } : undefined}><bdi dir="ltr">{nameOnly ? shownPath.slice(shownPath.lastIndexOf("/") + 1) : shownPath}</bdi></span>
        {mobile && <details className="phone-reader-menu">
          <summary aria-label="File options">•••</summary>
          <div className="phone-reader-options">
            {tabs}
            <button type="button" onClick={reader.reload}>Reload</button>
            {(isMarkdown || canPreviewHtml || formattedJSON !== null || csvTable !== null) && <button type="button" onClick={() => setRendered(!rendered)}>{rendered ? "Show source" : "Show preview"}</button>}
            {onAnnotateSelection && view.status === "loaded" && !view.file.image && !showFormatted && !showHtml && !showTable && <button type="button" onPointerDown={() => { pressed.current = currentSelection()?.draft ?? null; }} onClick={annotateSelection}>Annotate selection</button>}
            <p>{shownPath}</p>
            {view.status === "loaded" && <p>{view.file.line_count} lines · Read-only</p>}
          </div>
        </details>}
        {!mobile &&
        <div className="file-viewer-actions" data-slot="actions">
          {!reader.editing && (isMarkdown || canPreviewHtml || formattedJSON !== null || csvTable !== null) && (
            // An icon toggle at button height; names and tooltips carry the mode (FS-03.R139).
            <div className="file-viewer-form" role="group" aria-label={isMarkdown ? "Markdown display" : isHtml ? "HTML display" : csvTable ? "CSV display" : "JSON display"}>
              <button type="button" aria-pressed={showRendered || showHtml || showFormatted || showTable} aria-label={formLabel} disabled={formDisabled} title={formTooltip} onClick={() => setRendered(true)}>{csvTable ? <TableIcon /> : isMarkdown || isHtml ? <EyeIcon /> : <IndentIcon />}</button>
              <button type="button" aria-pressed={!showRendered && !showHtml && !showFormatted && !showTable} aria-label="Source" title="Source" onClick={() => setRendered(false)}><CodeIcon /></button>
            </div>
          )}
          {reader.editor && !reader.editing && view.status === "loaded" && <button type="button" className="file-viewer-icon" aria-label="Edit" disabled={!view.file.editable || !view.file.revision} title={view.file.editable ? "Edit" : `Read-only: ${editRefusal(view.file.edit_refusal)}`} onClick={() => reader.setEditing(true)}><PencilIcon /></button>}
          {!reader.editing && onAnnotateSelection && view.status === "loaded" && !view.file.image && !showFormatted && !showHtml && !showTable && (
            <button type="button" className="ad-button-secondary" onPointerDown={() => { pressed.current = currentSelection()?.draft ?? null; }} onClick={(click) => { click.currentTarget.focus(); annotateSelection(); }}>Annotate selection</button>
          )}
          {actions}
          {onClose && !tabs && <button type="button" className={closeIcon ? "ad-button-icon" : "ad-button-secondary"} onClick={() => {
            if (reader.editor && draftPersistenceUnsafe()) void confirmDraftLeave().then((allowed) => { if (allowed) onClose(); });
            else onClose();
          }} aria-label={closeIcon ? closeLabel : undefined} title={closeIcon ? closeLabel : undefined}>{closeIcon ? <span aria-hidden="true">×</span> : closeLabel}</button>}
        </div>}
      </header>
      {menuFailure && (
        <p className="file-viewer-error file-viewer-menu-failure" role="alert">
          {menuFailure.title}: {menuFailure.body} <button type="button" className="ad-button-secondary" onClick={clearMenuFailure}>Dismiss</button>
        </p>
      )}
      {selectionHint && view.status === "loaded" && <p className="file-viewer-meta" role="status">Select text in the file to annotate it.</p>}
      {view.status === "loaded" && (!mobile || view.file.truncated || reader.freshness.available || reader.freshness.stale) && (
        <p className="file-viewer-meta" data-slot="metadata">
          {view.file.image ? "Image preview" : view.file.truncated
            ? `Showing the first ${view.file.line_count} lines — this file is larger than the viewer reads.`
            : `${view.file.line_count} line${view.file.line_count === 1 ? "" : "s"}`}
          {" · read "}
          <time dateTime={view.readAt.toISOString()}>{view.readAt.toLocaleTimeString()}</time>
          <span className="file-freshness-indicator" data-changing={reader.freshness.changing || undefined} role="img" aria-label={reader.freshness.changing ? "File changing or updating" : "File checked"} />
          {reader.freshness.available && " · Update available"}
          {showReload && !mobile && (reader.freshness.available || !reader.freshness.followed) && !reader.freshness.stale && <> · <button type="button" className="file-viewer-inline-action" disabled={reader.editing} title={reader.editing ? "Save or Cancel the edit before reloading." : undefined} onClick={reader.reload}>Reload</button></>}
          {reader.freshness.stale && <span role="alert"> · Stale: {reader.freshness.stale} <button type="button" onClick={reader.reload} disabled={reader.editing}>Retry</button></span>}
          {reader.editor && !view.file.editable && <span> · Read-only: {editRefusal(view.file.edit_refusal)}</span>}
        </p>
      )}
      {sourceOffsets && (
        <div className="file-source-nav file-viewer-meta" role="group" aria-label="Source pages">
          <span aria-live="polite">Lines {firstSourceLine}–{lastSourceLine} of {source?.line_count}</span>
          <button type="button" className="file-viewer-inline-action" aria-disabled={sourcePage === 0} onClick={() => changeSourcePage(0)}>First</button>
          <button type="button" className="file-viewer-inline-action" aria-disabled={sourcePage === 0} onClick={() => changeSourcePage(sourcePage - 1)}>Previous</button>
          <button type="button" className="file-viewer-inline-action" aria-disabled={sourcePage === sourceOffsets.length - 2} onClick={() => changeSourcePage(sourcePage + 1)}>Next</button>
          <button type="button" className="file-viewer-inline-action" aria-disabled={sourcePage === sourceOffsets.length - 2} onClick={() => changeSourcePage(sourceOffsets.length - 2)}>Last</button>
        </div>
      )}
      <div
        className="file-viewer-body"
        data-html-preview={showHtml ? "true" : undefined}
        data-slot="content"
        ref={bodyRef}
        onContextMenu={openSelectionMenu}
        // Only the loaded document records a position: the Reading… or error
        // placeholder's own scroll (clamped to its top) must not replace it.
        onScroll={() => {
          if (!bodyRef.current || view.status !== "loaded" || showHtml || reader.editing) return;
          positions.current[mode] = captureAnchor(bodyRef.current, mode, firstSourceLine);
          reader.positionsChanged();
        }}
      >
        {view.status === "loading" && <p className="tab-placeholder">Reading…</p>}
        {view.status === "error" && <p className="file-viewer-error" role="alert">{view.reason}{showReload && !mobile && <> <button type="button" className="file-viewer-inline-action" onClick={reader.reload}>Retry</button></>}</p>}
        {reader.editing && reader.editor && editInitial ? (
          <FileEditor key={draftKey(reader.editor.identity)} identity={reader.editor.identity} initial={editInitial} displayMode={mode}
            load={reader.read} save={reader.editor.save}
            onSaved={(file) => { reader.apply(file); reader.setEditing(false); }}
            onCancel={reader.cancelEdit} />
        ) : view.status === "loaded" && (view.file.image ? (
          <FileImage key={view.readAt.getTime()} image={view.file.image} path={view.file.path} onRetry={showReload && !mobile ? reader.reload : undefined} />
        ) : showHtml ? (
          <HtmlPreview key={view.readAt.getTime()} content={view.file.content} path={view.file.path} onContextMenu={pathScoped && (onOpenInBrowser || revealInFinder) ? (x, y) => openFileMenu(x, y) : undefined} />
        ) : showTable ? (
          <CsvTable rows={csvTable.rows} columns={csvTable.columns} sort={csvSort}
            onSort={(sort) => setCsvSortState({ path: shownPath, sort })}
            hasHeader={csvHeaderState?.path === shownPath && csvHeaderState.enabled}
            onHeaderChange={(enabled) => setCsvHeaderState({ path: shownPath, enabled })} />
        ) : showRendered ? (
          <div className="file-viewer-rendered">
            <SanitizedMarkdown highlightCode={!largeFile} text={view.file.content} onOpenFile={onOpenFile} sourcePath={view.file.path} onOpenInBrowser={onOpenInBrowser} localLinks={pathScoped} />
          </div>
        ) : (
          <>
            {csvNote && <p className="file-viewer-note" role="status">{csvNote}</p>}
            {largeFile ? (
              <PlainSource
                text={sourceOffsets ? view.file.content.slice(sourceOffsets[sourcePage], sourceOffsets[sourcePage + 1]) : showFormatted ? formattedJSON! : view.file.content}
                firstLine={firstSourceLine}
                lines={sourceOffsets ? lastSourceLine - firstSourceLine + 1 : showFormatted ? 0 : view.file.line_count}
                sparseNumbers={Boolean(sourceOffsets)}
                markedLine={link.line}
              />
            ) : (
              <CodeBlock language={view.file.language || "text"} className={`language-${view.file.language || "text"}`} showLineNumbers={!showFormatted} markedLine={link.line}>
                {showFormatted ? formattedJSON! : view.file.content}
              </CodeBlock>
            )}
          </>
        ))}
      </div>
      <PointerContextMenu menu={menu} onClose={() => setMenu(null)} />
    </aside>
  );
}

function imageBlob(image: NonNullable<FileContent["image"]>) {
  return new Blob([Uint8Array.from(atob(image.data), (char) => char.charCodeAt(0))], { type: image.mime_type });
}

function FileImage({ image, path, onRetry }: { image: NonNullable<FileContent["image"]>; path: string; onRetry?: () => void }) {
  const [src, setSrc] = useState("");
  const [failed, setFailed] = useState(false);
  useEffect(() => {
    if (!["image/png", "image/jpeg", "image/webp", "image/gif"].includes(image.mime_type)) {
      setFailed(true);
      return;
    }
    try {
      const url = URL.createObjectURL(imageBlob(image));
      setSrc(url);
      return () => URL.revokeObjectURL(url);
    } catch { setFailed(true); }
  }, [image]);
  return failed ? <p className="file-viewer-error" role="alert">This image could not be displayed. {onRetry ? <button type="button" className="file-viewer-inline-action" onClick={onRetry}>Retry</button> : "Choose Reload to try again."}</p>
    : <img className="file-viewer-image" src={src || undefined} alt={path} onError={() => setFailed(true)} />;
}

function sourcePageOffsets(text: string): number[] {
  const offsets = [0];
  let end = 0;
  for (let line = 1; end < text.length; line++) {
    const newline = text.indexOf("\n", end);
    if (newline === -1) break;
    end = newline + 1;
    if (line % SOURCE_PAGE_LINES === 0 && end < text.length) offsets.push(end);
  }
  offsets.push(text.length);
  return offsets;
}

// Keep native selection across blocks on a source page. Isolate the cited
// line so the reader can scroll it into view with ordinary DOM geometry.
const PlainSource = memo(function PlainSource({ text, lines, firstLine, sparseNumbers, markedLine }: {
  text: string; lines: number; firstLine: number; sparseNumbers: boolean; markedLine?: number;
}) {
  if (!lines) return <pre className="file-plain-source"><code>{text}</code></pre>;
  const blocks: ReactNode[] = [];
  const stride = Math.max(1, Math.ceil(lines / 2048));
  let start = 0;
  const afterLastLine = firstLine + lines;
  for (let first = firstLine; start < text.length;) {
    const marked = first === markedLine;
    const count = marked ? 1 : markedLine && markedLine > first ? Math.min(stride, markedLine - first) : stride;
    let end = start;
    for (let i = 0; i < count && end < text.length; i++) {
      const newline = text.indexOf("\n", end);
      end = newline < 0 ? text.length : newline + 1;
    }
    // Bound gutter text too. For exceptionally dense files label block starts.
    const numbers = sparseNumbers ? String(first) : Array.from(
      { length: Math.min(count, afterLastLine - first) }, (_, i) => first + i,
    ).join("\n");
    blocks.push(
      <span key={first} data-file-line={first} data-numbers={numbers} data-file-marked={marked || undefined}>
        {text.slice(start, end)}
      </span>,
    );
    start = end;
    first += count;
  }
  return <pre className="file-plain-source"><code>{blocks}</code></pre>;
});

// Validate first, then change whitespace only: parsing and reserializing would
// round large integer IDs and could change escaped strings in the displayed file.
function formatJSON(source: string): string {
  JSON.parse(source);
  const tokens = source.match(/"(?:\\.|[^"\\])*"|[^\s]/g) ?? [];
  let depth = 0;
  let output = "";
  const newline = () => `\n${"  ".repeat(depth)}`;
  tokens.forEach((token, index) => {
    if (token === "{" || token === "[") {
      output += token;
      depth += 1;
      if (tokens[index + 1] !== "}" && tokens[index + 1] !== "]") output += newline();
    } else if (token === "}" || token === "]") {
      depth -= 1;
      if (tokens[index - 1] !== "{" && tokens[index - 1] !== "[") output += newline();
      output += token;
    } else if (token === ",") output += `,${newline()}`;
    else if (token === ":") output += ": ";
    else output += token;
    // Deeply nested input can expand quadratically through indentation.
    // Keep formatting bounded and fall back to Source when it becomes too large.
    if (depth > 128 || output.length > 2 * 1024 * 1024) throw new Error("JSON formatting limit");
  });
  return output;
}

// useReadingPosition shows a cited line once, otherwise puts the reader back
// where they were in this display mode: after mounting in another presentation,
// after a mode switch, after Reload, and whenever the body or its content is
// resized by a divider, the window or a late diagram (FS-03.R95, TS-08.R130).
function useReadingPosition(bodyRef: RefObject<HTMLDivElement | null>, reader: FileReader, mode: DisplayMode, enabled: boolean, firstSourceLine: number) {
  const { view, positions, pendingLine } = reader;
  useLayoutEffect(() => {
    const body = bodyRef.current;
    if (!enabled || !body || view.status !== "loaded") return undefined;
    const line = pendingLine.current;
    if (line !== null && mode === "source") {
      const target = body.querySelector(`[data-file-line="${line}"]`);
      pendingLine.current = null;
      if (target) target.scrollIntoView({ block: "center" });
      else body.scrollTop = 0;
      positions.current.source = captureAnchor(body, mode, firstSourceLine);
    } else {
      restoreAnchor(body, mode, positions.current[mode]);
    }
    if (typeof ResizeObserver === "undefined") return undefined;
    const observer = new ResizeObserver(() => restoreAnchor(body, mode, positions.current[mode]));
    observer.observe(body);
    if (body.firstElementChild) observer.observe(body.firstElementChild);
    return () => observer.disconnect();
  }, [view, mode, reader.link?.line, reader.jump, enabled, firstSourceLine]);
}

function anchorTargets(body: HTMLElement, mode: DisplayMode): HTMLElement[] {
  if (mode === "source") return [...body.querySelectorAll<HTMLElement>("[data-file-line]")];
  if (mode === "formatted") return [];
  return [...(body.querySelector(".file-viewer-rendered")?.children ?? [])] as HTMLElement[];
}

function anchorKey(element: HTMLElement, index: number, mode: DisplayMode) {
  return mode === "source" ? Number(element.dataset.fileLine) : index;
}

function captureAnchor(body: HTMLElement, mode: DisplayMode, firstSourceLine: number): ReadingAnchor | null {
  if (body.scrollTop <= 0) return firstSourceLine > 1 ? { key: firstSourceLine, offset: 0 } : null;
  if (mode === "formatted") return { key: 0, offset: -body.scrollTop };
  const top = body.getBoundingClientRect().top;
  const targets = anchorTargets(body, mode);
  const index = targets.findIndex((element) => element.getBoundingClientRect().bottom > top);
  if (index < 0) return null;
  return { key: anchorKey(targets[index], index, mode), offset: targets[index].getBoundingClientRect().top - top };
}

function restoreAnchor(body: HTMLElement, mode: DisplayMode, anchor: ReadingAnchor | null) {
  if (!anchor) {
    body.scrollTop = 0;
    return;
  }
  if (mode === "formatted") {
    body.scrollTop = -anchor.offset;
    return;
  }
  const targets = anchorTargets(body, mode);
  const target = targets.find((element, index) => anchorKey(element, index, mode) === anchor.key);
  // A reloaded file may have lost the anchored block; clamp to its end.
  if (!target) {
    body.scrollTop = body.scrollHeight;
    return;
  }
  const delta = target.getBoundingClientRect().top - body.getBoundingClientRect().top - anchor.offset;
  if (Math.abs(delta) >= 1) body.scrollTop += delta;
}

function selectionDraft(host: HTMLElement | null, path: string, rendered: boolean): { text: string; draft: AnnotationDraft } | null {
  const selection = window.getSelection();
  if (!selection || selection.rangeCount === 0 || !host || !selection.anchorNode || !selection.focusNode ||
    !host.contains(selection.anchorNode) || !host.contains(selection.focusNode)) return null;
  const text = selection.toString();
  if (!text.trim()) return null;
  const draft: AnnotationDraft = { anchor_kind: "file", path, excerpt: clipAnnotationExcerpt(text.trim()), instruction: "" };
  if (!rendered) {
    const range = selection.getRangeAt(0);
    const plain = host.querySelector(".file-plain-source");
    if (plain && !plain.contains(range.commonAncestorContainer)) return null;
    const [start, end] = plain ? plainSelectionLines(plain, range) : [
      fileLineForNode(range.startContainer, host),
      fileLineForNode(range.endContainer, host),
    ];
    if (!start || !end) return null;
    draft.start_line = Math.min(start, end);
    draft.end_line = Math.max(start, end);
  }
  return { text, draft };
}

function plainSelectionLines(source: Element, range: Range) {
  let first: number | null = null;
  let last: number | null = null;
  for (const block of source.querySelectorAll<HTMLElement>("[data-file-line]")) {
    const node = block.firstChild as Text;
    if (range.comparePoint(node, 0) > 0) break;
    if (range.comparePoint(node, node.length) < 0) continue;
    const from = range.startContainer === node ? range.startOffset : 0;
    const to = range.endContainer === node ? range.endOffset : node.length;
    if (from >= to) continue;
    const line = Number(block.dataset.fileLine);
    first ??= line + countNewlinesBefore(node.data, from);
    // The exclusive end can follow a newline without selecting any of the
    // next line. A selected newline belongs to the line it terminates.
    last = line + countNewlinesBefore(node.data, to - 1);
  }
  return [first, last];
}

function countNewlinesBefore(text: string, offset: number) {
  let count = 0;
  for (let newline = text.indexOf("\n"); newline >= 0 && newline < offset; newline = text.indexOf("\n", newline + 1)) count++;
  return count;
}

function fileLineForNode(node: Node, host: HTMLElement): number | null {
  const element = node.nodeType === Node.ELEMENT_NODE ? node as Element : node.parentElement;
  const line = element?.closest<HTMLElement>("[data-file-line]");
  if (!line || !host.contains(line)) return null;
  const value = Number(line.dataset.fileLine);
  return value > 0 ? value : null;
}
