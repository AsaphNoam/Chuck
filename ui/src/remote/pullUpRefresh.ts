import { useEffect, useState } from "react";
import { flushSync } from "react-dom";

// A full pull takes about 40% of the viewport height of finger travel (FS-20.R60).
export const PULL_FRACTION = 0.4;
export const pullThreshold = () => window.innerHeight * PULL_FRACTION;
// A focused text field blocks the pull only while its text changed this recently.
export const TYPING_PAUSE_MS = 1000;
// Movement below this is a tap or a wobble, not a pull, and shows no hint.
const PULL_HINT = 12;
const BOTTOM_SLACK = 8;
const TEXT_FIELD = "input, textarea, select, [contenteditable='true']";
const EXCLUDED = `${TEXT_FIELD}, [role='dialog'], .phone-sheet, .dialog-overlay`;
const OVERLAY = "[role='dialog'], .phone-sheet, .dialog-overlay";

export type PullState = "idle" | "pulling" | "armed" | "refreshing";
type PullFeedback = { state: PullState; progress: number };
const IDLE: PullFeedback = { state: "idle", progress: 0 };

const atBottom = () => window.scrollY + window.innerHeight >= document.documentElement.scrollHeight - BOTTOM_SLACK;
let lastInput = -Infinity;
// Focus alone (an open composer) does not block the pull; recent edits or focus inside a sheet do.
const typing = () => {
  const focused = document.activeElement;
  if (!(focused instanceof HTMLElement)) return false;
  if (focused.closest(OVERLAY)) return true;
  return focused.matches(TEXT_FIELD) && Date.now() - lastInput < TYPING_PAUSE_MS;
};
const noteInput = (event: Event) => {
  if (event.target instanceof Element && event.target.matches(TEXT_FIELD)) lastInput = Date.now();
};

export function usePullUpRefresh(enabled: boolean, onRefresh: () => void): PullFeedback {
  const [feedback, setFeedback] = useState<PullFeedback>(IDLE);
  useEffect(() => {
    if (!enabled) return;
    let startY: number | null = null;
    let startX = 0;
    let threshold = pullThreshold();
    let captured = false;
    let feedbackVisible = false;
    let armed = false;
    const reset = () => { startY = null; captured = false; feedbackVisible = false; armed = false; setFeedback(IDLE); };
    const onStart = (event: TouchEvent) => {
      reset();
      if (event.touches.length !== 1 || typing() || !atBottom()) return;
      if (event.target instanceof Element && event.target.closest(EXCLUDED)) return;
      startY = event.touches[0].clientY;
      startX = event.touches[0].clientX;
      threshold = pullThreshold();
    };
    const onMove = (event: TouchEvent) => {
      if (startY === null) return;
      if (event.touches.length !== 1) return reset();
      const distance = startY - event.touches[0].clientY;
      if (!captured) {
        const horizontal = Math.abs(event.touches[0].clientX - startX);
        if (distance < 0 || (horizontal >= PULL_HINT && horizontal > distance)) return reset();
        if (distance <= horizontal) return;
        if (!event.cancelable) return reset();
        captured = true;
      }
      event.preventDefault();
      armed = distance >= threshold;
      feedbackVisible ||= distance >= PULL_HINT;
      setFeedback({
        state: armed ? "armed" : feedbackVisible ? "pulling" : "idle",
        progress: Math.max(0, Math.min(distance / threshold, 1.5)),
      });
    };
    const onEnd = () => {
      if (startY === null) return;
      if (armed && atBottom()) {
        startY = null;
        flushSync(() => setFeedback({ state: "refreshing", progress: 1 }));
        onRefresh();
        return;
      }
      reset();
    };
    window.addEventListener("input", noteInput, true);
    window.addEventListener("touchstart", onStart, { passive: true });
    window.addEventListener("touchmove", onMove, { passive: false });
    window.addEventListener("touchend", onEnd);
    window.addEventListener("touchcancel", reset);
    return () => {
      window.removeEventListener("input", noteInput, true);
      window.removeEventListener("touchstart", onStart);
      window.removeEventListener("touchmove", onMove);
      window.removeEventListener("touchend", onEnd);
      window.removeEventListener("touchcancel", reset);
      setFeedback(IDLE);
    };
  }, [enabled, onRefresh]);
  return feedback;
}
