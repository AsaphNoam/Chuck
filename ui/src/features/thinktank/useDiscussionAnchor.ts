import { useCallback, useEffect, useLayoutEffect, useRef, type RefObject } from "react";

// `restored` marks an offset the reader layout last restored; it stands until the
// operator scrolls or acts in the discussion, so clamping the anchor into view
// while a file is open does not shift where closing the reader returns it.
type Anchor = { el: Element; offset: number; visible: boolean; restored?: boolean };

// Opening, switching or closing the docked reader restacks the room header and
// narrows or widens the discussion, so entries reflow inside both the room and
// the discussion scroll containers. Keep what the operator last acted from or
// saw — the clicked contribution link, else the top visible entry — at the same
// place in the discussion, and keep a visible anchor within what both containers
// show (FS-21.R59).
export function useDiscussionAnchor(list: RefObject<HTMLElement | null>, layoutKey: string) {
  const anchor = useRef<Anchor | null>(null);
  const restoring = useRef(false);

  const remember = useCallback((target?: EventTarget | null) => {
    const ol = list.current;
    if (!ol) return;
    const acted = target instanceof Element && ol.contains(target) ? target.closest("a, button") ?? target : null;
    if (!acted && anchor.current?.restored) return;
    const view = visibleWindow(ol);
    const kept = anchor.current?.el;
    const candidates = [acted, kept && ol.contains(kept) ? kept : null];
    const el = candidates.find((c): c is Element => !!c && within(c.getBoundingClientRect(), view)) ?? edgeContent(ol, view);
    anchor.current = el
      ? { el, offset: el.getBoundingClientRect().top - ol.getBoundingClientRect().top, visible: within(el.getBoundingClientRect(), view) }
      : null;
  }, [list]);

  // Scrolling either container changes what the operator sees; the scroll a
  // restore itself causes is delivered before the next animation frame.
  useEffect(() => {
    const ol = list.current;
    const room = ol?.closest(".think-tank");
    if (!ol) return;
    const onScroll = () => {
      if (restoring.current) return;
      if (anchor.current) anchor.current.restored = false;
      remember();
    };
    ol.addEventListener("scroll", onScroll, { passive: true });
    room?.addEventListener("scroll", onScroll, { passive: true });
    return () => {
      ol.removeEventListener("scroll", onScroll);
      room?.removeEventListener("scroll", onScroll);
    };
  }, [list, remember]);

  useLayoutEffect(() => {
    const ol = list.current;
    const a = anchor.current;
    if (!ol || !a || !a.el.isConnected || !ol.contains(a.el)) return;
    restoring.current = true;
    const frame = requestAnimationFrame(() => { restoring.current = false; });
    a.restored = true;
    ol.scrollTop += a.el.getBoundingClientRect().top - ol.getBoundingClientRect().top - a.offset;
    if (a.visible) {
      const view = visibleWindow(ol);
      const box = a.el.getBoundingClientRect();
      if (box.bottom > view.bottom) ol.scrollTop += Math.min(box.bottom - view.bottom, box.top - view.top);
      else if (box.top < view.top) ol.scrollTop -= view.top - box.top;
    }
    return () => { cancelAnimationFrame(frame); restoring.current = false; };
  // Only a reader layout change restores the anchor.
  // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [layoutKey]);

  return remember;
}

// Without an acted-on element, anchor the lowest content wholly in view, so a long
// contribution's reflow above it cannot move what the operator was reading; an
// entry taller than the view falls back to the entry spanning its lower edge.
function edgeContent(ol: Element, view: { top: number; bottom: number }) {
  const shown = [...ol.children].filter((li) => {
    const box = li.getBoundingClientRect();
    return box.bottom > view.top && box.top < view.bottom;
  });
  for (const li of shown.reverse()) {
    const inside = [li, ...li.querySelectorAll("*")].filter((el) => within(el.getBoundingClientRect(), view));
    if (inside.length) return inside[inside.length - 1];
  }
  return shown[0] ?? null;
}

// The part of the discussion visible through both the list and the room.
function visibleWindow(ol: Element) {
  const listBox = ol.getBoundingClientRect();
  const roomBox = ol.closest(".think-tank")?.getBoundingClientRect() ?? listBox;
  return { top: Math.max(listBox.top, roomBox.top), bottom: Math.min(listBox.bottom, roomBox.bottom) };
}

function within(box: DOMRect, view: { top: number; bottom: number }) {
  return box.height > 0 && box.top >= view.top - 1 && box.bottom <= view.bottom + 1;
}
