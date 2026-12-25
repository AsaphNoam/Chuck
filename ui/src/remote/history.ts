import type { TranscriptWindow } from "../api/client";
import type { TranscriptEvent } from "../api/types";

// The phone's transcript windows and how each event moves them (TS-08.R191,
// FS-20.R13, TS-13.R18). Every function is pure: when to read, retry or cancel
// belongs to `usePhoneHistory`, and where the page is scrolled to the reader.

// Reads that may reconnect shown history to a live window that moved past it.
export const RECOVERY_PAGES = 3;

/** Older windows cover seqs before `anchor`; while they are shown, the live
 *  window reads from the anchor, inclusive, so the two stay contiguous and a
 *  message that opens there keeps growing whole (TS-13.R18). */
export interface ShownHistory {
  anchor: number;
  /** The conversation revision these pages were read under. */
  revision: number;
  events: TranscriptEvent[];
  hasMore: boolean;
  /** The live window start this history already reaches. */
  recoveredLiveStart: number;
  /** Pages read back from a live window that moved past the shown history. */
  bridge?: Bridge;
}

interface Bridge { events: TranscriptEvent[]; end: number; pages: number }

/** The next older window, read ahead and not shown until View more. `before` is
 *  the seq it adjoins; `anchor` seeds the first older window. */
export interface ReadAhead { before: number; anchor: number; revision: number; page: Pick<TranscriptWindow, "events" | "has_more"> }

export interface PhoneHistory {
  shown: ShownHistory | null;
  ahead: ReadAhead | null;
  /** View more was selected while the next window was still unread. */
  wanted: boolean;
  /** The contiguous run of live events read under this anchor and revision. When
   *  a recovered live window slides, the span it slid over joins the shown
   *  history from this run, so the tail stays on screen and nothing is read again
   *  (FS-20.R13, BUG-PHONE-JITTER-1). Windows that no longer overlap restart it. */
  run: { key: string; latest: TranscriptWindow; events: TranscriptEvent[] } | null;
}

export const EMPTY_HISTORY: PhoneHistory = { shown: null, ahead: null, wanted: false, run: null };

/** The live query's latest answer. A placeholder is the previous window, held
 *  while its replacement loads. */
export interface LiveWindow { agentId: string; latest: TranscriptWindow | undefined; placeholder: boolean }

/** A read of an older window (`older`) or of the gap to the live one (`bridge`).
 *  It keeps what it was started from, so its answer joins only that. */
export type HistoryRead =
  | { kind: "older"; before: number; anchor: number; revision: number }
  | { kind: "bridge"; before: number; edge: number; end: number; revision: number; bridge?: Bridge };

export function joinEvents(events: TranscriptEvent[]) {
  return [...new Map(events.map((event) => [event.seq, event])).values()].sort((a, b) => (a.seq ?? 0) - (b.seq ?? 0));
}

const firstSeq = (events: TranscriptEvent[] | undefined) => events?.[0]?.seq;
const revisionOf = (latest: { history_revision?: number } | undefined) => latest?.history_revision ?? 0;

/** What the windows amount to for the screen. `openRevision` is the revision of
 *  the older or bridge read in flight, if any. */
export function viewHistory({ shown, ahead }: PhoneHistory, { latest, placeholder }: LiveWindow, openRevision?: number) {
  const liveStart = firstSeq(latest?.events);
  // Older pages read under another revision never join the authoritative window.
  const stale = !!latest && !placeholder && [shown?.revision, ahead?.revision, openRevision].some((revision) => revision !== undefined && revision !== revisionOf(latest));
  return {
    liveStart,
    stale,
    gap: !!shown && !stale && !placeholder && !!latest?.has_more && shown.recoveredLiveStart !== liveStart,
    hasOlder: shown ? shown.hasMore : !!latest?.has_more,
  };
}

/** The recorded events on screen, joined across windows. The live tail stays out
 *  once an answered live read shows a gap. A refresh in flight cannot tell, so it
 *  keeps drawing the previous tail. */
export function shownEvents({ shown }: PhoneHistory, latest: TranscriptWindow | undefined, { stale, gap }: { stale: boolean; gap: boolean }) {
  return joinEvents([...(stale ? [] : shown?.events ?? []), ...(gap ? [] : latest?.events ?? [])]);
}

/** Takes in the live query's answer. Applying the same answer again changes
 *  nothing, so a replayed render sees the same windows. */
export function observeLive(history: PhoneHistory, live: LiveWindow, openRevision?: number): PhoneHistory {
  const { shown, run: kept } = history;
  const { latest, placeholder, agentId } = live;
  const { stale, gap, liveStart } = viewHistory(history, live, openRevision);
  if (!shown || stale) return kept ? { ...history, run: null } : history;
  // The first anchored request may still be pending when the live window
  // jumps. Its placeholder already adjoins the banked page at the anchor.
  const adjoining = liveStart === shown.anchor && revisionOf(latest) === shown.revision;
  if (!latest || liveStart === undefined || (placeholder && !adjoining)) return history;

  const key = `${agentId}:${shown.anchor}:${revisionOf(latest)}`;
  const run = kept?.key === key ? kept.events : [];
  const runStart = firstSeq(run) ?? Infinity;
  const runEnd = run[run.length - 1]?.seq;
  const overlaps = runEnd !== undefined && runStart <= liveStart && liveStart <= runEnd;
  // Everything that slid out is kept until the recovery it belongs to lands.
  const recovered = shown.recoveredLiveStart;
  const slid = overlaps ? run.filter((event) => (event.seq ?? 0) >= recovered && (event.seq ?? 0) < liveStart) : [];
  const next = kept?.key === key && kept.latest === latest ? history : { ...history, run: { key, latest, events: [...slid, ...latest.events] } };
  const from = firstSeq(slid);
  if (gap && recovered < liveStart && from !== undefined && from <= recovered) {
    return { ...next, shown: { ...shown, events: joinEvents([...shown.events, ...slid]), recoveredLiveStart: liveStart, bridge: undefined } };
  }
  if (gap && runEnd !== undefined && runEnd < liveStart && runStart <= recovered && recovered <= runEnd) {
    // Preserve the connected live run before a disjoint window replaces it.
    // The bridge will reread its last event, which may have grown.
    const connected = run.filter((event) => (event.seq ?? 0) >= recovered);
    return { ...next, shown: { ...shown, events: joinEvents([...shown.events, ...connected]) } };
  }
  return next;
}

/** The older window that ends where the shown history starts. */
export function olderRead({ shown }: PhoneHistory, latest: TranscriptWindow | undefined): HistoryRead | null {
  const liveStart = firstSeq(latest?.events);
  const anchor = shown?.anchor ?? liveStart;
  const before = firstSeq(shown?.events) ?? liveStart;
  if (!anchor || !before || !latest) return null;
  return { kind: "older", before, anchor, revision: shown?.revision ?? revisionOf(latest) };
}

/** The next read that reconnects shown history to the live window, or `spent`
 *  once its budget is used and the phone returns to the latest messages. */
export function bridgeRead(shown: ShownHistory, liveStart: number): HistoryRead | "spent" {
  const { bridge } = shown;
  if ((bridge?.pages ?? 0) >= RECOVERY_PAGES) return "spent";
  const before = firstSeq(bridge?.events) ?? liveStart;
  return {
    kind: "bridge", before, revision: shown.revision, bridge,
    edge: Math.max(shown.anchor, shown.events[shown.events.length - 1]?.seq ?? 0),
    // The bridge ends where its first page started, even when the live window
    // slides while later pages are read; the slid span then joins from the live
    // run (FS-20.R13).
    end: bridge?.end ?? before,
  };
}

/** Takes in a completed read. `null` means the conversation was revised since
 *  the read began, and nothing read under the old revision may be kept. */
export function receivePage(read: HistoryRead, page: TranscriptWindow): ((history: PhoneHistory) => PhoneHistory) | null {
  if (revisionOf(page) !== read.revision) return null;
  if (read.kind === "older") {
    const { before, anchor, revision } = read;
    return (history) => ({ ...history, ahead: { before, anchor, revision, page: { events: page.events, has_more: page.has_more } } });
  }
  const events = [...page.events.filter((event) => (event.seq ?? 0) >= read.edge), ...(read.bridge?.events ?? [])];
  const connected = (firstSeq(page.events) ?? Infinity) <= read.edge;
  return (history) => {
    const { shown } = history;
    if (!shown) return history;
    return { ...history, shown: connected
      ? { ...shown, events: joinEvents([...shown.events, ...events]), recoveredLiveStart: read.end, bridge: undefined }
      : { ...shown, bridge: { events, end: read.end, pages: (read.bridge?.pages ?? 0) + 1 } } };
  };
}

/** Whether the window read ahead still ends where the shown history starts. */
export const aheadAdjoins = ({ shown, ahead }: PhoneHistory) => !!ahead && (!shown || ahead.before === firstSeq(shown.events));

/** Shows the window read ahead. A recovered bridge to the live window stays
 *  recovered (FS-20.R13). The first older window already meets the live one at
 *  the anchor, so a live window that then slides joins from the live run without
 *  another read. */
export function showAhead(history: PhoneHistory): PhoneHistory {
  const { shown, ahead } = history;
  if (!ahead) return history;
  return { ...history, ahead: null, wanted: false, shown: {
    recoveredLiveStart: ahead.anchor,
    ...shown,
    anchor: shown?.anchor ?? ahead.anchor,
    revision: ahead.revision,
    events: joinEvents([...ahead.page.events, ...(shown?.events ?? [])]),
    hasMore: ahead.page.has_more,
  } };
}
