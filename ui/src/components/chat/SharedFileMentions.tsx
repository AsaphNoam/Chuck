import { createContext, useContext, type ReactNode } from "react";
import type { FileLink } from "./renderers/filePath";
import { MarkedSourceText, useSourceTextRanges, type TextRange } from "./searchPassage";

// Shared-file mentions in desktop sent messages (FS-03.R131, TS-08.R182). The
// recorded `user_text` is never rewritten: each `@<path>` run inside the
// agent's project shared folder renders as a button showing the file name,
// and copying or annotating a selection that covers it yields the recorded run.

/** The agent's project `resource_dir`; empty when unknown. */
export const SharedRootContext = createContext("");

export type SharedMention = { start: number; end: number; path: string; rel: string };

const SPACE = /\s/;

/** Finds `@` mentions at a word boundary whose run up to whitespace names a
 *  file beneath root. A run with an empty, `.` or `..` segment stays text. */
export function findSharedMentions(text: string, root: string): SharedMention[] {
  if (!root || SPACE.test(root)) return [];
  const prefix = root.replace(/\/+$/, "") + "/";
  const out: SharedMention[] = [];
  for (let at = text.indexOf("@"); at !== -1; at = text.indexOf("@", at + 1)) {
    if (at > 0 && !SPACE.test(text[at - 1])) continue;
    let end = at + 1;
    while (end < text.length && !SPACE.test(text[end])) end++;
    const path = text.slice(at + 1, end);
    if (!path.startsWith(prefix)) continue;
    const rel = path.slice(prefix.length);
    if (!rel || rel.split("/").some((part) => part === "" || part === "." || part === "..")) continue;
    out.push({ start: at, end, path, rel });
  }
  return out;
}

function marked(text: string, from: number, to: number, ranges: TextRange[]): ReactNode[] {
  const out: ReactNode[] = [];
  let cursor = from;
  for (const range of ranges) {
    const start = Math.max(cursor, range.start);
    const end = Math.min(to, range.end);
    if (end <= start) continue;
    out.push(text.slice(cursor, start), <mark key={`${start}:${end}`} data-search-passage="true">{text.slice(start, end)}</mark>);
    cursor = end;
  }
  out.push(text.slice(cursor, to));
  return out;
}

/** A sent message's text with shared-file mentions as viewer buttons. */
export function UserMessageText({ text, onOpenFile }: { text: string; onOpenFile?: (link: FileLink | null) => void }) {
  const root = useContext(SharedRootContext);
  const ranges = useSourceTextRanges(text);
  const mentions = onOpenFile ? findSharedMentions(text, root) : [];
  if (!mentions.length) return <MarkedSourceText text={text} />;
  const content: ReactNode[] = [];
  let cursor = 0;
  for (const mention of mentions) {
    content.push(...marked(text, cursor, mention.start, ranges));
    const name = mention.rel.slice(mention.rel.lastIndexOf("/") + 1);
    const button = (
      <button
        type="button"
        className="shared-file-mention"
        data-recorded-text={text.slice(mention.start, mention.end)}
        title={mention.rel}
        aria-label={`Open ${name} in the file viewer`}
        onClick={() => onOpenFile?.({ path: mention.path })}
      >{name}</button>
    );
    // A search highlight touching the mention marks the whole button.
    const hit = ranges.some((range) => range.start < mention.end && range.end > mention.start);
    content.push(hit
      ? <mark key={`m${mention.start}`} data-search-passage="true">{button}</mark>
      : <span key={`m${mention.start}`}>{button}</span>);
    cursor = mention.end;
  }
  content.push(...marked(text, cursor, text.length, ranges));
  return <>{content}</>;
}
