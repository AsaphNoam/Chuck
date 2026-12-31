// The folder model behind both file explorers: the agent's Files tab
// (FS-05.R56) and the project Files dialog (FS-11.R12). Built once per listing
// from slash-separated paths; views then read one folder at a time.

export interface ExplorerFile<T> { path: string; name: string; item: T }

export interface FolderNode<T> {
  path: string;
  name: string;
  folders: FolderNode<T>[];
  files: ExplorerFile<T>[];
  /** Files at every depth below. */
  count: number;
  /** Newest time below, or the folder's own time when it holds no files. */
  newest: string;
}

export const baseName = (path: string) => path.slice(path.lastIndexOf("/") + 1);
export const parentPath = (path: string) => path.includes("/") ? path.slice(0, path.lastIndexOf("/")) : "";
export const isWithin = (path: string, folder: string) => folder === "" || path === folder || path.startsWith(`${folder}/`);

const byName = (a: { name: string; path: string }, b: { name: string; path: string }) => a.name.localeCompare(b.name) || a.path.localeCompare(b.path);

export type FolderTree<T> = Map<string, FolderNode<T>>;

/** Files keep the caller's order; folders sort by name. The root's path is "". */
export function buildTree<T>(
  files: { path: string; item: T; time?: string | null }[],
  directories: { path: string; time?: string | null }[] = [],
): FolderTree<T> {
  const tree: FolderTree<T> = new Map();
  const folder = (path: string): FolderNode<T> => {
    const known = tree.get(path);
    if (known) return known;
    const node: FolderNode<T> = { path, name: baseName(path), folders: [], files: [], count: 0, newest: "" };
    tree.set(path, node);
    if (path !== "") folder(parentPath(path)).folders.push(node);
    return node;
  };
  folder("");
  for (const { path } of directories) folder(path);
  for (const { path, item, time } of files) {
    folder(parentPath(path)).files.push({ path, name: baseName(path), item });
    for (let at = parentPath(path); ; at = parentPath(at)) {
      const node = folder(at);
      node.count++;
      if (time && time > node.newest) node.newest = time;
      if (at === "") break;
    }
  }
  for (const { path, time } of directories) {
    const node = folder(path);
    if (node.count === 0) node.newest = time ?? "";
  }
  for (const node of tree.values()) node.folders.sort(byName);
  return tree;
}

/** A folder holding only one folder is shown joined to it, so one press passes both. */
export function joinFolder<T>(node: FolderNode<T>): FolderNode<T> {
  let end = node;
  while (end.files.length === 0 && end.folders.length === 1) end = end.folders[0];
  return end;
}

/** The names from a row's first folder to its joined end, such as ["components", "chat"]. */
export function joinedNames(from: { path: string }, to: { path: string }): string[] {
  return to.path.slice(from.path.length - baseName(from.path).length).split("/");
}

export interface Crumb { path: string; label: string; shortened?: boolean; folded?: Crumb[] }

/** Root, then the last folders; the middle of a deep trail folds into one step. */
export function trailOf(folder: string, rootLabel: string, labelOf: (path: string) => string = baseName): Crumb[] {
  const steps: Crumb[] = [];
  for (let at = folder; at !== ""; at = parentPath(at)) steps.unshift({ path: at, label: labelOf(at) });
  const root = { path: "", label: rootLabel };
  if (steps.length <= 3) return [root, ...steps];
  return [root, { ...steps[steps.length - 3], shortened: true, folded: steps.slice(0, -2) }, ...steps.slice(-2)];
}

/**
 * A short location per search result: its last two folders, lengthened only while
 * another result with the same name would read the same.
 */
export function shortLocations(paths: string[], topLabel: string): Map<string, string> {
  const out = new Map<string, string>();
  const groups = new Map<string, string[]>();
  const add = (map: Map<string, string[]>, key: string, path: string) => {
    const known = map.get(key);
    if (known) known.push(path); else map.set(key, [path]);
  };
  for (const path of paths) add(groups, baseName(path), path);
  for (const group of groups.values()) {
    let open = [...new Set(group)];
    for (let depth = 2; open.length > 0; depth++) {
      const seen = new Map<string, string[]>();
      for (const path of open) {
        const folders = parentPath(path).split("/").filter(Boolean);
        const label = folders.length === 0 ? topLabel : `${folders.length > depth ? "… / " : ""}${folders.slice(-depth).join(" / ")}${folders.join(" / ") === topLabel ? " /" : ""}`;
        add(seen, label, path);
      }
      open = [];
      for (const [label, same] of seen) {
        // The depth bound ends a clash no further folder can settle, such as a
        // folder that shares the top level's own label.
        if (same.length === 1 || depth > 64) for (const path of same) out.set(path, label);
        else open.push(...same);
      }
    }
  }
  return out;
}

/** "25 min ago", "3 hr ago", "Yesterday", "Dec 24", or a dated year. */
export function formatModified(value: string | null, now = new Date()): string {
  if (!value) return "—";
  const at = new Date(value);
  if (Number.isNaN(at.getTime())) return "—";
  const minutes = Math.floor((now.getTime() - at.getTime()) / 60_000);
  if (minutes >= 0 && minutes < 1) return "Just now";
  if (minutes >= 0 && minutes < 60) return `${minutes} min ago`;
  if (minutes >= 0 && at.toDateString() === now.toDateString()) return `${Math.floor(minutes / 60)} hr ago`;
  const yesterday = new Date(now.getFullYear(), now.getMonth(), now.getDate() - 1);
  if (at.toDateString() === yesterday.toDateString()) return "Yesterday";
  return at.toLocaleDateString(undefined, { month: "short", day: "numeric", year: at.getFullYear() === now.getFullYear() ? undefined : "numeric" });
}
