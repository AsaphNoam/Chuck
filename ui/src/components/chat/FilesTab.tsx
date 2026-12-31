import { useEffect, useLayoutEffect, useMemo, useRef, useState, type MouseEventHandler, type MutableRefObject } from "react";
import { getTrackedFiles, openFileInBrowser } from "../../api/client";
import { PointerContextMenu, type PointerMenuState } from "../ui/PointerContextMenu";
import { webLinkActions } from "../../lib/linkActions";
import { copyText } from "../../lib/copyText";
import { useRevealInFinder } from "../../lib/revealInFinder";
import { useUiStore } from "../../store/uiStore";
import { CopyIcon, MoveRightIcon } from "../ui/icons";
import { EntryIcon, FileName, FolderName, FolderTrail, explorerKeys, useFolderFocus } from "../../features/explorer/Explorer";
import { buildTree, isWithin, joinFolder, joinedNames, parentPath, shortLocations, trailOf, type FolderNode } from "../../features/explorer/tree";
import { pathKey } from "../../features/fileTabs/model";
import type { TrackedFile } from "../../api/types";
import type { FileLink } from "./renderers/filePath";

/** Where the list was left, kept by the owner while a file is shown instead. */
export interface FilesPlace { folder: string; filter: string; scroll: number }

// The tree's first level is where files live; these ids cannot clash with a folder's name.
const WORKSPACE = "@workspace";
const SHARED = "@shared";
const OTHER = "@other";
const PLACES = [WORKSPACE, SHARED, OTHER];

/** A tracked path as a place plus the folders below it. Paths are compared as spelled. */
function placedPath(path: string, workspaceRoot: string, sharedRoot: string): string {
  const resolved: string[] = [];
  for (const part of (path.startsWith("/") ? path : `${workspaceRoot}/${path}`).split("/")) {
    if (part === "..") resolved.pop();
    else if (part && part !== ".") resolved.push(part);
  }
  const key = workspaceRoot || path.startsWith("/") ? `/${resolved.join("/")}` : pathKey(path);
  const below = (root: string) => root === "/" && key.startsWith("/") ? key.slice(1) : root !== "" && key.startsWith(`${root}/`) ? key.slice(root.length + 1) : null;
  if (!key.startsWith("/")) return key.startsWith("../") ? `${OTHER}/${key}` : `${WORKSPACE}/${key}`;
  // Either root may sit inside the other, so the longer one is asked first.
  const roots = [[WORKSPACE, pathKey(workspaceRoot)], [SHARED, pathKey(sharedRoot)]].sort((a, b) => b[1].length - a[1].length);
  for (const [place, root] of roots) {
    const rest = below(root);
    if (rest !== null) return `${place}/${rest}`;
  }
  return `${OTHER}${key}`;
}

function FileRow({ file, path, name, where, onDiffClick, onOpenFile, onPathContextMenu, onCopy }: { file: TrackedFile; path: string; name: string; where?: string; onCopy: (path: string) => void; onDiffClick: (seq: number) => void; onOpenFile?: (link: FileLink) => void; onPathContextMenu: MouseEventHandler<HTMLElement> }) {
  const content = <><EntryIcon name={name} /><span className="explorer-label"><FileName name={name} />{where && <span className="explorer-where">{where}</span>}</span></>;
  return (
    <li className="explorer-row" data-slot="row">
      {onOpenFile ? (
        <button type="button" className="explorer-open" data-explorer-row="" data-path={path} data-file-path={file.path} title={file.path} onContextMenu={onPathContextMenu} onClick={() => onOpenFile({ path: file.path })}>{content}</button>
      ) : (
        <span className="explorer-open" title={file.path} onContextMenu={onPathContextMenu}>{content}</span>
      )}
      <div className="explorer-side">
        <span className="explorer-meta" data-slot="metadata">{file.edit_count} edit{file.edit_count !== 1 ? "s" : ""}</span>
        <div className="explorer-actions" data-slot="actions">
          {file.has_diff && file.diff_refs.length > 0 && (
            <button type="button" className="ad-button-secondary" title="View diff in transcript" aria-label={`Diff ${name}`} onClick={() => onDiffClick(file.diff_refs[0].seq)}>Diff</button>
          )}
          <button type="button" className="ad-button-secondary" title="Copy path" aria-label={`Copy path of ${name}`} onClick={() => onCopy(file.path)}><CopyIcon /></button>
        </div>
      </div>
    </li>
  );
}

function FolderRow({ node, onOpen }: { node: FolderNode<TrackedFile>; onOpen: (path: string) => void }) {
  const end = joinFolder(node);
  const names = joinedNames(node, end);
  return (
    <li className="explorer-row" data-slot="row">
      <button type="button" className="explorer-open" data-explorer-row="" data-kind="directory" data-path={end.path} title={end.path.replace(/^@[^/]+\//, "")} onClick={() => onOpen(end.path)}>
        <EntryIcon name={node.name} folder />
        <span className="explorer-label"><FolderName names={names} /></span>
        <span className="explorer-meta">{end.count} file{end.count !== 1 ? "s" : ""}</span>
        <MoveRightIcon />
      </button>
    </li>
  );
}

/** The agent's tracked files as folders, one at a time (FS-05.R56, TS-08.R200). */
export function FilesTab({ agentId, sharedRoot = "", place, onReveal, onOpenFile }: { agentId: string; sharedRoot?: string; place?: MutableRefObject<FilesPlace>; onReveal?: (seq: number) => void; onOpenFile?: (link: FileLink) => void }) {
  const [menu, setMenu] = useState<PointerMenuState | null>(null);
  useEffect(() => setMenu(null), [agentId]);
  const pushError = useUiStore((state) => state.pushError);
  const revealInFinder = useRevealInFinder();
  const [files, setFiles] = useState<TrackedFile[]>([]);
  const [workspaceRoot, setWorkspaceRoot] = useState("");
  const [filter, setFilter] = useState(place?.current.filter ?? "");
  const [chosen, setChosen] = useState(place?.current.folder ?? "");
  // Unset until the first folder change, so opening the list never animates.
  const [entering, setEntering] = useState<"in" | "back" | undefined>(undefined);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState<string | null>(null);
  const mountedRef = useRef(true);
  const list = useRef<HTMLDivElement>(null);
  const search = useRef<HTMLInputElement>(null);

  useEffect(() => {
    mountedRef.current = true;
    setLoading(true);
    setError(null);
    getTrackedFiles(agentId)
      .then((r) => { if (mountedRef.current) { setFiles(r.files); setWorkspaceRoot(r.workspace_root ?? ""); } })
      .catch((e: unknown) => { if (mountedRef.current) setError(e instanceof Error ? e.message : "Failed"); })
      .finally(() => { if (mountedRef.current) setLoading(false); });
    return () => { mountedRef.current = false; };
  }, [agentId]);

  const placed = useMemo(() => files
    .map((item) => ({ path: placedPath(item.path, workspaceRoot, sharedRoot), item }))
    .sort((a, b) => a.path.slice(a.path.lastIndexOf("/") + 1).localeCompare(b.path.slice(b.path.lastIndexOf("/") + 1)) || a.path.localeCompare(b.path)), [files, workspaceRoot, sharedRoot]);
  const tree = useMemo(() => buildTree(placed), [placed]);
  const placeName = (id: string) => id === SHARED ? "Shared folder" : id === OTHER ? "Other locations" : pathKey(workspaceRoot).split("/").pop() || "Project files";

  // A folder whose files are gone falls back to the nearest one still there.
  let folder = chosen;
  while (folder !== "" && !tree.has(folder)) folder = parentPath(folder);
  const node = tree.get(folder)!;
  const needle = filter.trim().toLowerCase();
  const matches = needle ? placed.filter(({ item }) => item.path.toLowerCase().includes(needle)) : [];
  const shown = (path: string) => { const id = path.split("/", 1)[0]; return PLACES.includes(id) ? placeName(id) + path.slice(id.length) : path; };
  const where = needle ? shortLocations(matches.map(({ path }) => shown(path)), "") : null;

  const focusAfterMove = useFolderFocus(list, search, !loading);
  const openFolder = (next: string) => {
    focusAfterMove(folder);
    setEntering(isWithin(next, folder) ? "in" : "back");
    setChosen(next);
    if (place) place.current = { ...place.current, folder: next, scroll: 0 };
  };
  const restored = useRef(false);
  useLayoutEffect(() => {
    if (loading || restored.current || !list.current) return;
    restored.current = true;
    if (place) list.current.scrollTop = place.current.scroll;
  }, [loading, place]);

  // Prefer the parent's reveal (switches to the transcript tab first, since its
  // content is unmounted while the Files tab is active); fall back to an in-place
  // scroll if used standalone.
  const handleDiff = (seq: number) => {
    if (onReveal) {
      onReveal(seq);
      return;
    }
    const el = document.querySelector(`[data-seq="${seq}"]`);
    if (el) el.scrollIntoView({ behavior: "smooth", block: "center" });
  };

  if (loading) return <p className="tab-placeholder" data-ui="tracked-list" data-state="loading" data-variant="files">Loading…</p>;
  if (error) return <p className="tab-error" data-ui="tracked-list" data-state="error" data-variant="files">{error}</p>;

  const row = ({ path, item }: { path: string; item: TrackedFile }) => (
    <FileRow key={path + item.path} file={item} path={path} name={path.slice(path.lastIndexOf("/") + 1)} where={where?.get(shown(path))}
      onCopy={(value) => { void copyText(value, pushError); }} onDiffClick={handleDiff} onOpenFile={onOpenFile} onPathContextMenu={(event) => {
        event.preventDefault();
        setMenu({ x: event.clientX, y: event.clientY, actions: webLinkActions(item.path, pushError, (value) => openFileInBrowser(agentId, value), revealInFinder) });
      }} />
  );
  const contents = (at: FolderNode<TrackedFile>, label: string) => (
    <ul className="explorer-items" data-slot="items" aria-label={label}>
      {at.folders.map((child) => <FolderRow key={child.path} node={child} onOpen={openFolder} />)}
      {at.files.map(row)}
    </ul>
  );

  const empty = files.length === 0 || (needle !== "" && matches.length === 0);
  return (
    <div className="explorer" data-ui="tracked-list" data-state={empty ? "empty" : undefined} data-variant="files"
      onKeyDown={(event) => explorerKeys(event, list.current, folder !== "" && !needle ? () => openFolder(parentPath(folder)) : undefined)}>
      <div className="explorer-filter" data-slot="filter">
        <input
          ref={search}
          type="search"
          placeholder={`Search ${files.length} file${files.length !== 1 ? "s" : ""}`}
          value={filter}
          onChange={(e) => {
            setFilter(e.target.value);
            setEntering(undefined);
            if (place) place.current = { ...place.current, filter: e.target.value, scroll: 0 };
          }}
          aria-label="Search files"
        />
      </div>
      {needle !== "" && matches.length > 0 && <p className="explorer-trail explorer-matches" role="status" data-slot="count">{matches.length} {matches.length === 1 ? "match" : "matches"}</p>}
      {needle === "" && folder !== "" && <FolderTrail crumbs={trailOf(folder, "All files", (path) => path.includes("/") ? path.slice(path.lastIndexOf("/") + 1) : placeName(path))} onOpen={openFolder} />}
      {empty ? (
        <p className="tab-placeholder" role="status">{needle ? "No files match this search." : "No files tracked yet."}</p>
      ) : (
        <div key={needle ? "search" : folder} className="explorer-list" ref={list} data-entering={entering}
          onScroll={(event) => { if (place) place.current = { ...place.current, scroll: event.currentTarget.scrollTop }; }}>
          {needle
            ? <ul className="explorer-items" data-slot="items" aria-label="Matching files">{matches.map(row)}</ul>
            : folder !== ""
              ? contents(node, shown(folder))
              : PLACES.map((id) => tree.get(id)).filter((at) => at !== undefined).map((at) => (
                <section key={at.path} className="explorer-place">
                  <h4>{placeName(at.path)}</h4>
                  {contents(at, placeName(at.path))}
                </section>
              ))}
        </div>
      )}
      <PointerContextMenu menu={menu} onClose={() => setMenu(null)} />
    </div>
  );
}
