import { useCallback, useEffect, useRef, useState, type RefObject } from "react";
import { selectionWithin } from "../lib/annotations";
import { PhoneIcon } from "./PhoneIcon";

export type SelectedAnnotation = { source: HTMLElement; text: string; seq: number };

// The pencil leaves with the selection, so the captured event holds focus for
// the tray to return to (TS-08.R134). It is focusable only until focus leaves it
// for somewhere other than a dialog, so ordinary taps never focus a message.
function holdReturnFocus(source: HTMLElement) {
  if (!source.hasAttribute("tabindex")) {
    source.tabIndex = -1;
    const release = (event: FocusEvent) => {
      if (event.relatedTarget instanceof Element && event.relatedTarget.closest("[role=dialog]")) return;
      source.removeAttribute("tabindex");
      source.removeEventListener("focusout", release);
    };
    source.addEventListener("focusout", release);
  }
  source.focus({ preventScroll: true });
}

/** Offers Annotate for text selected inside one message (TS-08.R134). */
export function SelectionPencil({ listRef, onCapture }: { listRef: RefObject<HTMLDivElement | null>; onCapture: (selection: SelectedAnnotation) => void }) {
  const [selected, setSelected] = useState<SelectedAnnotation | null>(null);
  const pressed = useRef<SelectedAnnotation | null>(null);

  const readSelection = useCallback(() => {
    if (pressed.current) return;
    const selection = window.getSelection();
    const node = selection?.rangeCount && !selection.isCollapsed ? selection.getRangeAt(0).commonAncestorContainer : null;
    const element = node instanceof HTMLElement ? node : node?.parentElement;
    const source = element?.closest<HTMLElement>("[data-annotation-seq]");
    const text = source && listRef.current?.contains(source) ? selectionWithin(source) : null;
    setSelected(source && text ? { source, text, seq: Number(source.dataset.annotationSeq) } : null);
  }, [listRef]);

  useEffect(() => {
    document.addEventListener("selectionchange", readSelection);
    return () => document.removeEventListener("selectionchange", readSelection);
  }, [readSelection]);

  const clearPress = () => {
    pressed.current = null;
    readSelection();
  };

  if (!selected?.source.isConnected) return null;
  const capture = (selection: SelectedAnnotation) => {
    pressed.current = null;
    if (!listRef.current?.contains(selection.source)) return;
    window.getSelection()?.removeAllRanges();
    setSelected(null);
    holdReturnFocus(selection.source);
    onCapture(selection);
  };
  return (
    <button
      type="button"
      className="phone-selection-pencil"
      aria-label="Annotate selected text"
      onPointerDown={(event) => {
        if (event.button !== 0) return;
        // Touch can clear the browser's selection before click.
        pressed.current = selected;
        event.preventDefault();
      }}
      onPointerUp={(event) => {
        if (!pressed.current || event.button !== 0) return;
        const rect = event.currentTarget.getBoundingClientRect();
        if (event.clientX < rect.left || event.clientX > rect.right || event.clientY < rect.top || event.clientY > rect.bottom) {
          clearPress();
          return;
        }
        capture(pressed.current);
      }}
      onPointerCancel={clearPress}
      onPointerLeave={(event) => { if (event.pointerType === "mouse" && event.buttons) clearPress(); }}
      onClick={(event) => { if (event.detail === 0) capture(selected); }}
    >
      <PhoneIcon name="annotate" size={17} />
    </button>
  );
}
