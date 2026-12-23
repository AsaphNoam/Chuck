import { forwardRef, useCallback, useEffect, useImperativeHandle, useLayoutEffect, useRef, type TextareaHTMLAttributes } from "react";

export interface AutoGrowTextareaProps extends Omit<TextareaHTMLAttributes<HTMLTextAreaElement>, "style"> {
  /** CSS length that caps growth; beyond it the field scrolls (composers pass `40vh`). */
  maxHeight?: string;
}

const measurementProperties = [
  "box-sizing", "width", "padding", "border-width", "border-style",
  "min-height", "max-height", "overflow-x", "overflow-y", "scrollbar-gutter", "scrollbar-width",
  "font", "line-height", "letter-spacing", "word-spacing", "text-indent", "text-transform",
  "tab-size", "direction", "white-space", "overflow-wrap", "word-break",
] as const;

function measureHeight(el: HTMLTextAreaElement) {
  if (!el.getClientRects().length) return "auto";

  // Resetting the visible textarea to its rows floor can move an ancestor's
  // scroll position before we restore the height. Measure outside that layout.
  const doc = el.ownerDocument;
  const computed = getComputedStyle(el);
  const measure = doc.createElement("textarea");
  measure.rows = el.rows;
  measure.wrap = el.wrap;
  measure.value = el.value;
  measure.inert = true;
  measure.style.cssText = "position: fixed; top: 0; left: 0; visibility: hidden; height: auto;";
  for (const property of measurementProperties) {
    measure.style.setProperty(property, computed.getPropertyValue(property));
  }
  doc.body.append(measure);
  const height = measure.scrollHeight + measure.offsetHeight - measure.clientHeight;
  measure.remove();
  return `${height}px`;
}

// The one textarea for ui/src (FS-02.R66, TS-08.R88): no resize grip, and its height follows its
// content. The measurement starts at the natural `rows`/CSS min-height floor.
export const AutoGrowTextarea = forwardRef<HTMLTextAreaElement, AutoGrowTextareaProps>(function AutoGrowTextarea(
  { maxHeight, onInput, ...props },
  ref,
) {
  const inner = useRef<HTMLTextAreaElement>(null);
  useImperativeHandle(ref, () => inner.current as HTMLTextAreaElement, []);

  const fit = useCallback(() => {
    const el = inner.current;
    if (!el) return;
    // Sized imperatively, never through a JSX style (presentation contract).
    el.style.maxHeight = maxHeight ?? "";
    el.style.overflowY = maxHeight ? "auto" : "hidden";
    const height = measureHeight(el);
    if (el.style.height !== height) el.style.height = height;
  }, [maxHeight]);

  // Every render, so controlled values, form resets and default values all refit.
  useLayoutEffect(fit);
  useEffect(() => {
    window.addEventListener("resize", fit);
    return () => window.removeEventListener("resize", fit);
  }, [fit]);

  return (
    <textarea
      ref={inner}
      onInput={(event) => {
        fit();
        onInput?.(event);
      }}
      {...props}
    />
  );
});
