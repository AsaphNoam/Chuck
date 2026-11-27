import { useCallback, useRef, useState } from "react";
import { expandPicks, shiftPicks, type InlinePick } from "./inlinePicks";

/** Inline pick ranges for a composer without its own edit history, such as the
 *  phone composer (FS-20.R58, TS-08.R180). The owner keeps the visible text;
 *  `expand` gives the canonical draft text to save and send. */
export function useInlinePicks() {
  const [picks, setPicks] = useState<InlinePick[]>([]);
  const ref = useRef<InlinePick[]>([]);
  const set = useCallback((next: InlinePick[]) => {
    ref.current = next;
    setPicks(next);
  }, []);
  const clear = useCallback(() => set([]), [set]);
  /** Moves picks across one edit and returns the canonical next text. */
  const edit = (before: string, after: string, caretAfter: number, added?: InlinePick) => {
    const next = shiftPicks(before, after, caretAfter, ref.current);
    set(added ? [...next, added] : next);
    return expandPicks(after, ref.current);
  };
  return { picks, current: () => ref.current, clear, edit };
}
