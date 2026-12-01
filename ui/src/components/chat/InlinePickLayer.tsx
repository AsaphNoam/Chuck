import { useEffect, useLayoutEffect, useRef, type ReactNode, type RefObject } from "react";
import { pickLength, type InlinePick } from "./inlinePicks";

// Text metrics the layer copies so its wrapping matches the textarea.
const METRICS = [
  "boxSizing", "fontFamily", "fontSize", "fontWeight", "fontStyle", "fontVariant", "fontStretch",
  "letterSpacing", "wordSpacing", "lineHeight", "textTransform", "textIndent", "textAlign", "tabSize",
  "paddingTop", "paddingRight", "paddingBottom", "paddingLeft",
  "borderTopWidth", "borderRightWidth", "borderBottomWidth", "borderLeftWidth",
] as const;

const PICKS_CLASS = "has-inline-picks";

/** InlinePickLayer paints picked command names blue over the composer's
 *  textarea (FS-03.R121, TS-08.R180). The textarea stays the only editable and
 *  accessible surface: this layer is hidden from assistive technology, takes
 *  no pointer input and mirrors the textarea's wrapping and scroll. It renders
 *  only while picks exist; otherwise the textarea paints its own text. */
export function InlinePickLayer({ textareaRef, text, picks }: {
  textareaRef: RefObject<HTMLTextAreaElement | null>;
  text: string;
  picks: InlinePick[];
}) {
  const layer = useRef<HTMLDivElement>(null);
  const active = picks.length > 0;

  // Copy the textarea's geometry on every commit and on layout changes that
  // reflow it without a commit (window, pane or viewport resizing).
  useLayoutEffect(() => {
    const el = textareaRef.current;
    if (!el) return;
    el.classList.remove(PICKS_CLASS);
    if (!active || !layer.current) return;
    copyGeometry(el, layer.current);
    el.classList.add(PICKS_CLASS);
  });

  useEffect(() => {
    const el = textareaRef.current;
    if (!el || !active) return;
    const sync = () => { if (layer.current) layer.current.scrollTop = el.scrollTop; };
    const relayout = () => { if (layer.current) copyGeometry(el, layer.current); };
    el.addEventListener("scroll", sync);
    window.addEventListener("resize", relayout);
    const observer = typeof ResizeObserver === "undefined" ? null : new ResizeObserver(relayout);
    observer?.observe(el);
    if (el.offsetParent) observer?.observe(el.offsetParent);
    return () => {
      el.removeEventListener("scroll", sync);
      window.removeEventListener("resize", relayout);
      observer?.disconnect();
      el.classList.remove(PICKS_CLASS);
    };
  }, [textareaRef, active]);

  if (!active) return null;
  const parts: ReactNode[] = [];
  let at = 0;
  for (const pick of [...picks].sort((a, b) => a.start - b.start)) {
    parts.push(text.slice(at, pick.start));
    parts.push(<span key={pick.start} className="composer-pick-name">{pick.name}</span>);
    at = pick.start + pickLength(pick) - 1;
  }
  parts.push(text.slice(at));
  // A trailing newline needs a following character to keep its line box.
  return <div ref={layer} className="composer-pick-layer" aria-hidden="true">{parts}{"\u200b"}</div>;
}

function copyGeometry(el: HTMLTextAreaElement, div: HTMLDivElement) {
  const style = getComputedStyle(el);
  for (const name of METRICS) div.style[name] = style[name];
  // A relayout runs while the textarea's own text is hidden; read the colour
  // it paints without the picks class.
  const hidden = el.classList.contains(PICKS_CLASS);
  if (hidden) el.classList.remove(PICKS_CLASS);
  div.style.color = getComputedStyle(el).color;
  if (hidden) el.classList.add(PICKS_CLASS);
  div.style.top = `${el.offsetTop}px`;
  div.style.left = `${el.offsetLeft}px`;
  div.style.width = `${el.offsetWidth}px`;
  div.style.height = `${el.offsetHeight}px`;
  // Keep the textarea's scrollbar gutter out of the layer's text width.
  const gutter = el.offsetWidth - el.clientWidth - parseFloat(style.borderLeftWidth) - parseFloat(style.borderRightWidth);
  div.style.paddingRight = `${parseFloat(style.paddingRight) + Math.max(0, gutter)}px`;
  div.scrollTop = el.scrollTop;
}
