import { useEffect, useRef, useState, type KeyboardEvent, type PointerEvent as ReactPointerEvent } from "react";
import { flushSync } from "react-dom";
import { useSaveGroupOrder } from "../../api/config";
import { UNGROUPED_KEY } from "../../lib/groups";

const same = (a: string[], b: string[]) => a.length === b.length && a.every((key, index) => key === b[index]);
const EDGE = 72;

/** The keys with one moved `by` places, or the same array when it cannot move. */
export function moveKey(keys: string[], key: string, by: number): string[] {
  const from = keys.indexOf(key);
  const to = from + by;
  if (from < 0 || to < 0 || to >= keys.length) return keys;
  const next = keys.filter((entry) => entry !== key);
  next.splice(to, 0, key);
  return next;
}

/**
 * Reordering a project's groups by pointer, keyboard or menu (FS-02.R94, TS-08.R202).
 * `stack` holds one child per rendered group, each containing `[data-agent-group]`.
 * While a group is held the stack folds to headings and shifts so the held heading
 * stays under the pointer; the caller renders `held` as a floating copy.
 */
export function useGroupReorder(project: string | undefined, saved: string[]) {
  const stack = useRef<HTMLDivElement>(null);
  const heldNode = useRef<HTMLDivElement>(null);
  const [held, setHeld] = useState<{ key: string; left: number; width: number } | null>(null);
  const [preview, setPreview] = useState<string[] | null>(null);
  const [status, setStatus] = useState("");
  const cancel = useRef<(() => void) | null>(null);
  const { order, save } = useSaveGroupOrder(project, saved);
  useEffect(() => () => cancel.current?.(), []);

  const nodes = () => [...(stack.current?.children ?? [])] as HTMLElement[];
  const nodeOf = (key: string) => nodes().find((node) => keyOf(node) === key);

  /** Commits a state change and slides every group from where it was. */
  const slide = (change: () => void) => {
    const before = new Map(nodes().map((node) => [node, node.getBoundingClientRect().top]));
    change();
    if (window.matchMedia?.("(prefers-reduced-motion: reduce)").matches) return;
    for (const node of nodes()) {
      const top = before.get(node);
      const by = top === undefined ? 0 : top - node.getBoundingClientRect().top;
      if (by) node.animate?.([{ transform: `translateY(${by}px)` }, { transform: "none" }], { duration: 180, easing: "cubic-bezier(.2,.8,.2,1)" });
    }
  };

  const namedKeys = () => nodes().map(keyOf).filter((key) => key && key !== UNGROUPED_KEY);

  const move = (key: string, by: number) => {
    const keys = namedKeys();
    const next = moveKey(keys, key, by);
    if (next === keys) return;
    slide(() => flushSync(() => save(next)));
    setStatus(`${key}, position ${next.indexOf(key) + 1} of ${next.length}`);
  };

  const start = (key: string, event: ReactPointerEvent<HTMLElement>) => {
    const header = event.currentTarget.closest<HTMLElement>(".agent-group-header");
    const root = stack.current;
    if (event.button !== 0 || cancel.current || !header || !root) return;
    event.preventDefault();
    event.currentTarget.focus({ preventScroll: true });
    const pointer = event.pointerId;
    const startY = event.clientY;
    const grabbed = startY - header.getBoundingClientRect().top;
    const initial = namedKeys();
    let keys = initial;
    let y = startY;
    let shift = 0;
    let frame = 0;

    const place = () => {
      if (heldNode.current) heldNode.current.style.top = `${y - grabbed}px`;
      const top = root.getBoundingClientRect().top;
      // Offsets ignore the slide in progress, so a moving heading never flips the target back.
      const others = nodes().filter((node) => keyOf(node) !== key && keyOf(node) !== UNGROUPED_KEY);
      const at = others.filter((node) => y > top + node.offsetTop + node.offsetHeight / 2).length;
      const next = moveKey(keys, key, at - keys.indexOf(key));
      if (next === keys || same(next, keys)) return;
      keys = next;
      slide(() => flushSync(() => setPreview(next)));
    };
    // A folded list longer than the window scrolls while the pointer rests near an edge.
    const scroll = () => {
      const box = root.getBoundingClientRect();
      const last = root.lastElementChild as HTMLElement | null;
      const bottom = box.top + (last ? last.offsetTop + last.offsetHeight : 0);
      const by = y < EDGE && box.top < EDGE ? 8 : y > window.innerHeight - EDGE && bottom > window.innerHeight - EDGE ? -8 : 0;
      if (by) { shift += by; root.style.transform = `translateY(${shift}px)`; place(); }
      frame = requestAnimationFrame(scroll);
    };
    const begin = () => {
      const box = header.getBoundingClientRect();
      slide(() => {
        root.style.minHeight = `${root.offsetHeight}px`;
        flushSync(() => { setPreview(initial); setHeld({ key, left: box.left, width: box.width }); });
        shift = box.top - header.getBoundingClientRect().top;
        root.style.transform = `translateY(${shift}px)`;
      });
      frame = requestAnimationFrame(scroll);
    };
    const cleanup = () => {
      window.removeEventListener("pointermove", onMove);
      window.removeEventListener("pointerup", onUp);
      window.removeEventListener("pointercancel", onCancel);
      window.removeEventListener("blur", onBlur);
      window.removeEventListener("keydown", onKey, true);
      cancelAnimationFrame(frame);
      cancel.current = null;
    };
    const finish = (commit: boolean) => {
      cleanup();
      if (!frame) return;
      slide(() => {
        flushSync(() => { if (commit && !same(keys, initial)) save(keys); setPreview(null); setHeld(null); });
        root.removeAttribute("style");
        const node = nodeOf(key);
        if (node) window.scrollBy(0, node.getBoundingClientRect().top - (y - grabbed));
      });
      if (commit && !same(keys, initial)) setStatus(`${key}, position ${keys.indexOf(key) + 1} of ${keys.length}`);
    };
    const onMove = (next: PointerEvent) => {
      if (next.pointerId !== pointer) return;
      if (next.pointerType === "mouse" && !(next.buttons & 1)) {
        finish(false);
        return;
      }
      y = next.clientY;
      if (!frame && Math.abs(y - startY) < 4) return;
      if (!frame) begin();
      place();
    };
    const onUp = (next: PointerEvent) => { if (next.pointerId === pointer) finish(true); };
    const onCancel = (next: PointerEvent) => { if (next.pointerId === pointer) finish(false); };
    const onBlur = () => finish(false);
    const onKey = (next: globalThis.KeyboardEvent) => {
      if (next.key !== "Escape") return;
      next.preventDefault();
      next.stopPropagation();
      finish(false);
    };
    window.addEventListener("pointermove", onMove);
    window.addEventListener("pointerup", onUp);
    window.addEventListener("pointercancel", onCancel);
    window.addEventListener("blur", onBlur);
    window.addEventListener("keydown", onKey, true);
    cancel.current = cleanup;
  };

  const gripProps = (key: string) => ({
    onPointerDown: (event: ReactPointerEvent<HTMLElement>) => start(key, event),
    onKeyDown: (event: KeyboardEvent<HTMLElement>) => {
      const by = event.key === "ArrowUp" ? -1 : event.key === "ArrowDown" ? 1 : 0;
      if (!by || held) return;
      event.preventDefault();
      const grip = event.currentTarget;
      move(key, by);
      // Moving the section in the page drops focus from the grip inside it.
      grip.focus();
    },
  });

  return { stack, heldNode, held, status, order: preview ?? order, move, sort: () => slide(() => flushSync(() => save([]))), gripProps };
}

function keyOf(node: Element) {
  return node.querySelector<HTMLElement>("[data-agent-group]")?.dataset.agentGroup ?? "";
}
