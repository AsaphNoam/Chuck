// Picked command names shown inline in an agent composer (FS-03.R121,
// TS-08.R180). The textarea holds the visible text; each intact pick covers
// its name and separating space there, and stands for its canonical
// invocation (`/$review `) in the saved draft and delivered message.

export type InlinePick = { start: number; name: string; invocation: string };

/** Visible length of a pick: its name plus the separating space. */
export const pickLength = (pick: InlinePick) => pick.name.length + 1;

/** The visible name for an advertised command: no `/` or Codex `$` prefix. */
export function pickName(advertised: string) {
  return advertised.replace(/^\$/, "");
}

/** A readable label for an advertised command: no `/` or `$` prefix, hyphens
 *  and underscores as spaces, first letter capitalized (FS-03.R122). A
 *  namespace such as `plugin:skill` keeps its colon. */
export function readableName(advertised: string) {
  const words = advertised.replace(/^[/$]+/, "").replace(/[-_]+/g, " ").replace(/:(?=\S)/g, ": ").trim();
  return words ? words[0].toUpperCase() + words.slice(1) : advertised;
}

export function makePick(start: number, advertised: string): { pick: InlinePick; visible: string } {
  const name = pickName(advertised);
  return { pick: { start, name, invocation: `/${advertised} ` }, visible: `${name} ` };
}

export function sharedFileInvocation(path: string): string {
  return `@${/\s/.test(path) ? JSON.stringify(path) : path} `;
}

/** A picked shared file shows its last path segment and stands for its
 *  absolute-path mention. The name is never formatted as a command
 *  (FS-03.R123, TS-08.R182). */
export function makeFilePick(start: number, path: string): { pick: InlinePick; visible: string } {
  const name = path.slice(path.lastIndexOf("/") + 1) || path;
  return { pick: { start, name, invocation: sharedFileInvocation(path) }, visible: `${name} ` };
}

const ordered =(picks: InlinePick[]) => [...picks].sort((a, b) => a.start - b.start);

/** Expands intact picks in [from, to) of the visible text to their invocations.
 *  A pick only partly inside the range stays as its visible text. */
export function expandPicks(text: string, picks: InlinePick[], from = 0, to = text.length): string {
  let out = "";
  let at = from;
  for (const pick of ordered(picks)) {
    const end = pick.start + pickLength(pick);
    if (pick.start < from || end > to) continue;
    out += text.slice(at, pick.start) + pick.invocation;
    at = end;
  }
  return out + text.slice(at, to);
}

/** Whether [from, to) fully includes at least one pick. */
export function coversPick(picks: InlinePick[], from: number, to: number) {
  return picks.some((pick) => pick.start >= from && pick.start + pickLength(pick) <= to);
}

/** Drops picks whose visible text no longer matches, e.g. after an external write. */
export function validPicks(text: string, picks: InlinePick[]) {
  return picks.filter((pick) => text.slice(pick.start, pick.start + pickLength(pick)) === `${pick.name} `);
}

/** Moves picks across one edit of the visible text. The changed region is
 *  anchored at the caret after the edit so that a run of equal characters
 *  resolves to where the person actually typed. Picks after the edit shift;
 *  a pick the edit touches is dropped and its text becomes ordinary text. */
export function shiftPicks(before: string, after: string, caretAfter: number, picks: InlinePick[]): InlinePick[] {
  if (!picks.length || before === after) return picks;
  const maxSuffix = Math.min(before.length, Math.max(0, after.length - caretAfter));
  let suffix = 0;
  while (suffix < maxSuffix && before[before.length - 1 - suffix] === after[after.length - 1 - suffix]) suffix++;
  const maxPrefix = Math.min(before.length, after.length) - suffix;
  let prefix = 0;
  while (prefix < maxPrefix && before[prefix] === after[prefix]) prefix++;
  const from = prefix;
  const to = before.length - suffix;
  const delta = after.length - before.length;
  const out: InlinePick[] = [];
  for (const pick of picks) {
    const end = pick.start + pickLength(pick);
    const touched = from === to ? pick.start < from && from < end : from < end && to > pick.start;
    if (touched) continue;
    out.push(to <= pick.start ? { ...pick, start: pick.start + delta } : pick);
  }
  return out;
}

/** Puts the invocation of every complete pick in the selection on the
 *  clipboard. Returns the handled range, or null to leave the native copy. */
export function writePickClipboard(event: { currentTarget: HTMLTextAreaElement; clipboardData: DataTransfer; preventDefault(): void }, text: string, picks: InlinePick[]) {
  const { selectionStart: from, selectionEnd: to } = event.currentTarget;
  if (!coversPick(picks, from, to)) return null;
  event.preventDefault();
  event.clipboardData.setData("text/plain", expandPicks(text, picks, from, to));
  return { from, to };
}
