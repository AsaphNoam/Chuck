import { useEffect, useLayoutEffect, useRef, useState, type MutableRefObject, type RefObject } from "react";
import type { TranscriptEvent } from "../api/types";
import { recallPlace, rememberPlace } from "./scrollMemory";

const isAtLatest = () => window.scrollY + window.innerHeight >= document.documentElement.scrollHeight - 48;

/** The page just before older messages are added above the reader. */
export interface PrependFrom { height: number; top: number }

/** Keeps the message being read in place while the phone's conversation changes
 *  around it (TS-08.R191, FS-20.R52/R54). It moves the page and remembers where
 *  it was; which messages are shown is decided elsewhere. Returns whether the
 *  newest message is off screen. */
export function useReadingPlace({ agentId, listRef, prependFrom, rows, olderEvents, tab, ready, latest, running, stoppedError }: {
  agentId: string;
  listRef: RefObject<HTMLElement>;
  prependFrom: MutableRefObject<PrependFrom | null>;
  /** The drawn rows; a new identity means the list was drawn again. */
  rows: unknown;
  olderEvents: TranscriptEvent[] | undefined;
  tab: string;
  /** The conversation was read for this view, rather than held from before. */
  ready: boolean;
  /** The live answer behind the rows. */
  latest: unknown;
  running: boolean;
  /** Shown at the tail of a stopped chat, where it can push the newest off screen. */
  stoppedError: string | null;
}) {
  // Older messages went in above: keep the message being read where it was.
  useLayoutEffect(() => {
    if (!prependFrom.current) return;
    const { height, top } = prependFrom.current;
    prependFrom.current = null;
    window.scrollTo(0, top + document.documentElement.scrollHeight - height);
  }, [olderEvents]);

  // Reopening a chat returns to the message that was at the top of the screen, or
  // to the newest message when it was left there or is new (FS-20.R54).
  const placePath = `/agent/${agentId}`;
  const initialPlace = useRef(recallPlace(placePath));
  const placeRestored = useRef(false);
  useLayoutEffect(() => {
    if (placeRestored.current || !ready || !listRef.current) return;
    placeRestored.current = true;
    const place = initialPlace.current;
    const top = document.querySelector(".phone-header")?.getBoundingClientRect().bottom ?? 0;
    if (place && "row" in place) {
      const row = listRef.current.querySelector(`[data-place="${CSS.escape(place.row)}"]`) ?? listRef.current;
      window.scrollTo(0, window.scrollY + row.getBoundingClientRect().top - (row === listRef.current ? top : place.offset));
    } else {
      window.scrollTo(0, document.documentElement.scrollHeight);
    }
  }, [rows, tab, latest, ready]);

  // A refreshed window (new messages, a recovered connection) keeps the message
  // the person was reading where it was on screen (FS-20.R52, TS-13.R29).
  useLayoutEffect(() => {
    const place = recallPlace(placePath);
    if (!placeRestored.current || !listRef.current || !place || !("row" in place)) return;
    const row = listRef.current.querySelector(`[data-place="${CSS.escape(place.row)}"]`);
    const shift = row ? row.getBoundingClientRect().top - place.offset : 0;
    if (shift) window.scrollTo(0, window.scrollY + shift);
  }, [rows, placePath]);

  // A refusal or the returning composer can grow the chat tail without changing
  // the transcript. Keep that tail visible when the reader was at the newest.
  useLayoutEffect(() => {
    if (!listRef.current || !placeRestored.current || (!running && !stoppedError)) return;
    const place = recallPlace(placePath);
    if (!place || "newest" in place) window.scrollTo(0, document.documentElement.scrollHeight);
  }, [placePath, running, stoppedError]);

  const [awayFromLatest, setAwayFromLatest] = useState(false);
  // A live reply can push the newest message off screen without a scroll event.
  useEffect(() => { setAwayFromLatest(!isAtLatest()); }, [rows]);
  useEffect(() => {
    let frame = 0;
    const save = () => {
      frame = 0;
      const atLatest = isAtLatest();
      setAwayFromLatest(!atLatest);
      const list = listRef.current;
      if (!placeRestored.current || !list) return;
      if (atLatest) return rememberPlace(placePath, { newest: true });
      const top = document.querySelector(".phone-header")?.getBoundingClientRect().bottom ?? 0;
      const row = [...list.querySelectorAll<HTMLElement>("[data-place]")].find((item) => item.getBoundingClientRect().bottom > top);
      if (row) rememberPlace(placePath, { row: row.dataset.place!, offset: row.getBoundingClientRect().top });
    };
    const onScroll = () => { if (!frame) frame = requestAnimationFrame(save); };
    window.addEventListener("scroll", onScroll, { passive: true });
    return () => { cancelAnimationFrame(frame); window.removeEventListener("scroll", onScroll); };
  }, [placePath]);

  return awayFromLatest;
}
