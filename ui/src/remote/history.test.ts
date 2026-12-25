import { describe, expect, it } from "vitest";
import type { TranscriptWindow } from "../api/client";
import type { TranscriptEvent } from "../api/types";
import { aheadAdjoins, bridgeRead, EMPTY_HISTORY, observeLive, olderRead, receivePage, showAhead, shownEvents, viewHistory, type HistoryRead, type PhoneHistory } from "./history";

// TS-08.R191: the window transitions alone. `historyTraces.test.tsx` compares
// whole orders on the real screen.
const span = (from: number, to: number) => Array.from({ length: to - from + 1 }, (_, index) => ({ seq: from + index, type: "user_text", data: { text: `${from + index}` } }) as unknown as TranscriptEvent);
const page = (from: number, to: number, more = from > 1, revision = 0) => ({ agent_id: "a", events: span(from, to), has_more: more, history_revision: revision }) as TranscriptWindow;
const live = (latest: TranscriptWindow, placeholder = false) => ({ agentId: "a", latest, placeholder });
const seqs = (events: TranscriptEvent[]) => events.map((event) => event.seq);
const apply = (history: PhoneHistory, read: HistoryRead, window: TranscriptWindow) => receivePage(read, window)!(history);

/** Seqs 4–9 shown, with 7–9 live and nothing read ahead. */
function opened() {
  const first = page(7, 9);
  const history = showAhead(apply(EMPTY_HISTORY, olderRead(EMPTY_HISTORY, first)!, page(4, 6)));
  return observeLive(history, live(first));
}

describe("phone history transitions", () => {
  it("reads ahead without showing, then shows the page above the live window", () => {
    const first = page(7, 9);
    const read = olderRead(EMPTY_HISTORY, first)!;
    expect(read).toEqual({ kind: "older", before: 7, anchor: 7, revision: 0 });
    const ahead = apply(EMPTY_HISTORY, read, page(4, 6));
    expect(seqs(shownEvents(ahead, first, viewHistory(ahead, live(first))))).toEqual([7, 8, 9]);
    const history = showAhead({ ...ahead, wanted: true });
    expect(history).toMatchObject({ ahead: null, wanted: false, shown: { anchor: 7, hasMore: true, recoveredLiveStart: 7 } });
    expect(seqs(shownEvents(history, first, viewHistory(history, live(first))))).toEqual([4, 5, 6, 7, 8, 9]);
    expect(olderRead(history, first)).toMatchObject({ before: 4, anchor: 7 });
  });

  it("notices a page read ahead that no longer adjoins what is shown", () => {
    const history = opened();
    expect(aheadAdjoins({ ...history, ahead: { before: 4, anchor: 7, revision: 0, page: page(1, 3) } })).toBe(true);
    expect(aheadAdjoins({ ...history, ahead: { before: 7, anchor: 7, revision: 0, page: page(4, 6) } })).toBe(false);
  });

  it("rejects a page of either kind from another revision", () => {
    const history = opened();
    expect(receivePage(olderRead(history, page(7, 9))!, page(1, 3, false, 1))).toBeNull();
    expect(receivePage(bridgeRead(history.shown!, 20) as HistoryRead, page(17, 19, true, 1))).toBeNull();
  });

  it("treats pages as stale once the live window has another revision, and not from a placeholder", () => {
    const history = opened();
    expect(viewHistory(history, live(page(7, 9, true, 1))).stale).toBe(true);
    expect(viewHistory(history, live(page(7, 9, true, 1), true)).stale).toBe(false);
    // A read still open under the old revision is enough.
    expect(viewHistory(EMPTY_HISTORY, live(page(7, 9, true, 1)), 0).stale).toBe(true);
  });

  it("changes nothing when the same live answer is taken in again", () => {
    let history = opened();
    for (const window of [page(8, 10), page(14, 16)]) {
      history = observeLive(history, live(window));
      expect(observeLive(history, live(window))).toBe(history);
    }
  });

  it("joins what an overlapping live window slid over, with no read", () => {
    const history = observeLive(opened(), live(page(9, 11)));
    expect(viewHistory(history, live(page(9, 11))).gap).toBe(false);
    expect(seqs(shownEvents(history, page(9, 11), { stale: false, gap: false }))).toEqual([4, 5, 6, 7, 8, 9, 10, 11]);
  });

  it("bridges a disjoint live window in bounded reads and keeps what a read started from", () => {
    const window = page(18, 20);
    let history = observeLive(opened(), live(window));
    expect(viewHistory(history, live(window)).gap).toBe(true);
    const first = bridgeRead(history.shown!, 18) as HistoryRead;
    expect(first).toMatchObject({ kind: "bridge", before: 18, edge: 9, end: 18 });
    history = apply(history, first, page(15, 17));
    const second = bridgeRead(history.shown!, 18) as HistoryRead;
    expect(second.before).toBe(15);
    history = apply(history, second, page(12, 14));
    // The last allowed read reaches the shown history and rereads its last event.
    history = apply(history, bridgeRead(history.shown!, 18) as HistoryRead, page(9, 11));
    expect(history.shown).toMatchObject({ recoveredLiveStart: 18, bridge: undefined });
    expect(seqs(shownEvents(history, window, viewHistory(history, live(window))))).toEqual(seqs(span(4, 20)));
  });

  it("gives up after three reads that do not reach the shown history", () => {
    let history = observeLive(opened(), live(page(28, 30)));
    for (const end of [27, 24, 21]) history = apply(history, bridgeRead(history.shown!, 28) as HistoryRead, page(end - 2, end));
    expect(bridgeRead(history.shown!, 28)).toBe("spent");
  });

  it("ignores a bridge page after its history was dropped", () => {
    const read = bridgeRead(opened().shown!, 18) as HistoryRead;
    expect(apply(EMPTY_HISTORY, read, page(15, 17))).toBe(EMPTY_HISTORY);
  });
});
