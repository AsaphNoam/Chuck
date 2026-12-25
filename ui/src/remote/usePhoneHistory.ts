import { useEffect, useLayoutEffect, useMemo, useRef, useState } from "react";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import { getTranscriptWindow } from "../api/client";
import { aheadAdjoins, bridgeRead, EMPTY_HISTORY, observeLive, olderRead, receivePage, showAhead, shownEvents, viewHistory, type HistoryRead } from "./history";

// The phone reads history one bounded window at a time. View more shows one
// older window per selection, with the next one read ahead but unshown, until
// the conversation's start (FS-20.R13). The live window is smaller because every
// refresh during a streaming reply reads it again; an older one is read once.
const LIVE_PAGE = 500;
const OLDER_PAGE = 1500;
const errorText = (error: unknown) => (error instanceof Error ? error.message : String(error));

/** Reads one conversation's windows for the phone (TS-08.R191): the live query,
 *  and beside it at most one older or gap read. `history.ts` decides what each
 *  answer changes. `onPrepend` runs just before older messages are added above
 *  the reader, and `onDrop` when they are discarded. */
export function usePhoneHistory({ agentId, enabled, rev, epoch, onError, onPrepend, onDrop }: {
  agentId: string;
  enabled: boolean;
  rev: number;
  epoch: number;
  onError: (message: string | null) => void;
  onPrepend: () => void;
  onDrop: () => void;
}) {
  const client = useQueryClient();
  const [stored, setHistory] = useState(EMPTY_HISTORY);
  const [reading, setReading] = useState(false);
  const [aheadSettled, setAheadSettled] = useState(0);
  const [gapRetry, setGapRetry] = useState(0);
  const openRead = useRef<{ controller: AbortController; revision: number } | null>(null);
  // A background read that failed waits for the next View more, even when new
  // live events move the window's edge meanwhile.
  const aheadFailed = useRef(false);
  const wanted = useRef(false);
  useLayoutEffect(() => () => {
    openRead.current?.controller.abort();
    openRead.current = null;
  }, []);
  // A revised conversation drops older windows and any read still in flight,
  // then reads from the latest (TS-03.R91).
  const drop = () => {
    openRead.current?.controller.abort();
    openRead.current = null;
    aheadFailed.current = false;
    setHistory(EMPTY_HISTORY);
    setGapRetry(0);
    setReading(false);
    onDrop();
  };
  let history = stored;
  // Reset another agent's history before starting any reads for this agent.
  const historyAgent = useRef(agentId);
  if (historyAgent.current !== agentId) {
    historyAgent.current = agentId;
    history = EMPTY_HISTORY;
    drop();
  }

  const anchor = history.shown?.anchor;
  const transcript = useQuery({
    queryKey: ["transcript", agentId, rev, anchor, epoch],
    queryFn: ({ signal }) => getTranscriptWindow(agentId, { limit: LIVE_PAGE, sinceSeq: anchor === undefined ? undefined : anchor - 1 }, signal),
    // The observer can keep one placeholder during a refresh. Unobserved
    // live ticks do not keep their windows in the query cache.
    gcTime: 0,
    enabled,
    // An edited history never keeps its replaced window as a placeholder.
    placeholderData: (prev, previousQuery) => prev?.agent_id === agentId && previousQuery?.queryKey[4] === epoch ? prev : undefined,
  });
  const refresh = () => void client.invalidateQueries({ queryKey: ["transcript", agentId] });

  const live = { agentId, latest: transcript.data, placeholder: transcript.isPlaceholderData };
  // Taken in through React state, so a replay of this render still sees the same
  // previous windows.
  const observed = observeLive(history, live, openRead.current?.revision);
  if (observed !== history) {
    history = observed;
    setHistory(observed);
  }
  const { shown, ahead } = history;
  const { liveStart, stale, gap, hasOlder } = viewHistory(history, live, openRead.current?.revision);
  wanted.current = history.wanted;
  const events = useMemo(() => shownEvents(history, transcript.data, { stale, gap }), [shown, stale, gap, transcript.data]);

  // One older or gap read runs at a time. A cancelled one changes nothing, its
  // cleanup included: a newer read may already be open.
  const start = async (read: HistoryRead, onSuccess: () => void, onFailure: (err: unknown) => void) => {
    const controller = new AbortController();
    openRead.current = { controller, revision: read.revision };
    setReading(true);
    try {
      const page = await getTranscriptWindow(agentId, { limit: OLDER_PAGE, beforeSeq: read.before }, controller.signal);
      if (controller.signal.aborted) return;
      const receive = receivePage(read, page);
      if (!receive) {
        drop();
        refresh();
        return;
      }
      setHistory(receive);
      onSuccess();
    } catch (err) {
      if (!controller.signal.aborted) onFailure(err);
    } finally {
      if (!controller.signal.aborted) {
        openRead.current = null;
        setReading(false);
      }
    }
  };

  // Keep the next older window read ahead while the conversation has one.
  useEffect(() => {
    if (!enabled || !transcript.data || transcript.isPlaceholderData || stale || gap || ahead || openRead.current || !hasOlder) return;
    if (!history.wanted && aheadFailed.current) return;
    const read = olderRead(history, transcript.data);
    if (!read) return;
    void start(read, () => { aheadFailed.current = false; }, (err) => {
      aheadFailed.current = true;
      // Only a read the person asked for reports its failure.
      if (wanted.current) onError(errorText(err));
      setHistory((current) => ({ ...current, wanted: false }));
      setAheadSettled((value) => value + 1);
    });
  });

  // Show the window read ahead as soon as it is wanted and still adjoins the
  // shown history. Before any older window is shown it adjoins its own anchor,
  // and the live window rereads from there.
  useLayoutEffect(() => {
    if (stale || !history.wanted || !ahead) return;
    if (!aheadAdjoins(history)) {
      setHistory((current) => ({ ...current, ahead: null }));
      return;
    }
    onPrepend();
    setHistory(showAhead);
    onError(null);
  }, [history.wanted, ahead, shown, stale]);

  useEffect(() => {
    if (!enabled || transcript.isPlaceholderData || !gap || openRead.current || !shown || !liveStart) return;
    const read = bridgeRead(shown, liveStart);
    if (read === "spent") {
      // The read-ahead window adjoined the dropped history; the next one starts
      // from the latest window's edge.
      drop();
      onError("There was too much new activity to catch up in place. The phone returned to the latest messages.");
      return;
    }
    void start(read, () => onError(null), (err) => onError(errorText(err)));
  }, [agentId, enabled, transcript.isPlaceholderData, gap, gapRetry, shown, liveStart, aheadSettled, ahead]);

  // An edit revised this conversation: drop older windows and read from the start.
  const seenEpoch = useRef(epoch);
  useEffect(() => {
    if (seenEpoch.current === epoch) return;
    seenEpoch.current = epoch;
    drop();
  }, [epoch]);

  // A window read under a newer revision than the retained pages replaces them,
  // even when the revision event itself was missed.
  useEffect(() => {
    if (stale) drop();
  }, [stale]);

  const showEarlier = () => {
    if (gap) setGapRetry((value) => value + 1);
    else if (hasOlder) setHistory((current) => ({ ...current, wanted: true }));
  };

  return {
    transcript,
    /** Recorded events on screen, joined across windows and not yet folded. */
    events,
    /** The older pages alone; it changes when messages are added above. */
    olderEvents: shown?.events,
    hasOlder,
    loadingOlder: history.wanted || (gap && reading),
    canShowEarlier: gap || hasOlder,
    showEarlier,
    refresh,
  };
}
