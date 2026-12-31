import { Fragment, useEffect, useRef, type KeyboardEvent, type RefObject } from "react";
import { CodeIcon, FileIcon, FolderIcon, ImageIcon, MoveRightIcon, TableIcon } from "../../components/ui/icons";
import { isWithin, type Crumb } from "./tree";

// Presentation shared by the two file explorers (TS-08.R200).

const IMAGE = /\.(png|jpe?g|gif|webp|svg|avif|ico)$/i;
const TABLE = /\.(csv|tsv|json|jsonl|ndjson|xlsx?)$/i;
const TEXT = /\.(md|markdown|txt|pdf|docx?|log)$/i;

export function EntryIcon({ name, folder = false }: { name: string; folder?: boolean }) {
  if (folder) return <FolderIcon />;
  if (IMAGE.test(name)) return <ImageIcon />;
  if (TABLE.test(name)) return <TableIcon />;
  return TEXT.test(name) || !name.includes(".") ? <FileIcon /> : <CodeIcon />;
}

/**
 * A file name that shortens before its extension, so the type stays readable.
 * Assistive technology gets the name whole, not as the two visible parts.
 */
export function FileName({ name }: { name: string }) {
  const dot = name.lastIndexOf(".");
  const cut = dot > 0 ? dot : name.length;
  return (
    <>
      <span className="ad-visually-hidden">{name}</span>
      <span className="explorer-name" aria-hidden="true"><span>{name.slice(0, cut)}</span><span className="explorer-extension">{name.slice(cut)}</span></span>
    </>
  );
}

/** A folder row's name; the folders passed through on the way are muted. */
export function FolderName({ names }: { names: string[] }) {
  return (
    <span className="explorer-name">
      <span>{names.length > 1 && <span className="explorer-passed">{names.slice(0, -1).join(" / ")} / </span>}{names[names.length - 1]}</span>
      <span className="ad-visually-hidden"> folder</span>
    </span>
  );
}

export function FolderTrail({ crumbs, onOpen }: { crumbs: Crumb[]; onOpen: (path: string) => void }) {
  return (
    <nav className="explorer-trail" aria-label="Current folder">
      {crumbs.map((crumb, index) => index === crumbs.length - 1
        ? <span key={crumb.path} className="explorer-here" aria-current="location" title={crumb.label}>{crumb.label}</span>
        : (
          <Fragment key={crumb.path}>
            {crumb.folded ? <details className="explorer-folded"><summary aria-label="Ancestor folders">…</summary><div>{crumb.folded.map((step) => <button key={step.path} type="button" onClick={(event) => { event.currentTarget.closest("details")?.removeAttribute("open"); onOpen(step.path); }}>{step.label}</button>)}</div></details> : <button type="button" title={crumb.label} onClick={() => onOpen(crumb.path)}>{crumb.label}</button>}
            <MoveRightIcon />
          </Fragment>
        ))}
    </nav>
  );
}

const rowsIn = (list: HTMLElement | null) => [...(list?.querySelectorAll<HTMLElement>("[data-explorer-row]") ?? [])];

/** Up and Down move between rows; Backspace goes to the parent folder. */
export function explorerKeys(event: KeyboardEvent<HTMLElement>, list: HTMLElement | null, up?: () => void) {
  const row = event.target as HTMLElement;
  if (!row.hasAttribute("data-explorer-row") || event.altKey || event.ctrlKey || event.metaKey) return;
  const step = event.key === "ArrowDown" ? 1 : event.key === "ArrowUp" ? -1 : 0;
  if (step) {
    event.preventDefault();
    const rows = rowsIn(list);
    rows[rows.indexOf(row) + step]?.focus();
  } else if (event.key === "Backspace" && up) {
    event.preventDefault();
    up();
  }
}

/**
 * Keeps keyboard focus through folder navigation: the row pressed is replaced, so
 * focus moves to the first row, or to the folder just left when going back.
 * `ready` waits for a listing that is still being read.
 */
export function useFolderFocus(list: RefObject<HTMLElement>, fallback: RefObject<HTMLElement>, ready: boolean) {
  const pending = useRef<{ from: string } | null>(null);
  useEffect(() => {
    if (!pending.current || !ready) return;
    const { from } = pending.current;
    pending.current = null;
    const rows = rowsIn(list.current);
    // A joined row may end below the folder just left.
    const left = rows.find((row) => {
      const path = row.dataset.path ?? "";
      return row.dataset.kind === "directory" && (isWithin(from, path) || isWithin(path, from));
    });
    (left ?? rows[0] ?? fallback.current)?.focus();
  });
  return (from: string) => { pending.current = { from }; };
}
