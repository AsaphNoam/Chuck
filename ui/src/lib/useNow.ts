import { useSyncExternalStore } from "react";

// One clock for every elapsed time on screen; it stops when nothing shows one.
const listeners = new Set<() => void>();
let timer: number | undefined;
let now = Date.now();

const tick = () => {
  now = Date.now();
  for (const listener of listeners) listener();
};

function subscribe(listener: () => void) {
  if (listeners.size === 0) {
    now = Date.now();
    timer = window.setInterval(tick, 30_000);
  }
  listeners.add(listener);
  return () => {
    listeners.delete(listener);
    if (listeners.size === 0) window.clearInterval(timer);
  };
}

/** The current time, refreshed twice a minute. */
export const useNow = () => useSyncExternalStore(subscribe, () => now);
