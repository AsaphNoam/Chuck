import { useCallback, useEffect, useRef, useState } from "react";
import { useUiStore } from "../store/uiStore";

export type SurfaceFailure = { title: string; body: string };

/** A menu failure shown inside the surface that raised it, which may cover the
 *  desktop toast (a modal reader or dialog). A failure that lands after the
 *  surface has gone falls back to the toast, so it is never lost (FS-03.R138,
 *  INV §8). */
export function useSurfaceFailure() {
  const [failure, setFailure] = useState<SurfaceFailure | null>(null);
  const mounted = useRef(true);
  useEffect(() => {
    mounted.current = true;
    return () => { mounted.current = false; };
  }, []);
  const report = useCallback((title: string, body: string) => {
    if (mounted.current) setFailure({ title, body });
    else useUiStore.getState().pushError(title, body);
  }, []);
  const clear = useCallback(() => setFailure(null), []);
  return { failure, report, clear };
}
