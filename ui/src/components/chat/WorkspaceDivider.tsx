import { useRef, type KeyboardEvent, type PointerEvent } from "react";
import type { Range } from "./readerLayout";

const STEP = 16;
const LARGE_STEP = 64;

// A focusable vertical separator. Left/Right move it in that physical
// direction, Shift moves further, Home or a double-click restores the initial
// split. direction says whether moving right grows (1) or shrinks (-1) the
// pane it controls.
export function WorkspaceDivider({ variant, label, controls, range, direction, onResize, onReset }: {
  variant: "file" | "annotations" | "side-chat";
  label: string;
  controls: string;
  range: Range;
  direction: 1 | -1;
  onResize: (width: number) => void;
  onReset: () => void;
}) {
  const drag = useRef<{ x: number; width: number } | null>(null);
  const onKeyDown = (event: KeyboardEvent<HTMLDivElement>) => {
    if (event.key === "Home") {
      event.preventDefault();
      onReset();
      return;
    }
    if (event.key !== "ArrowLeft" && event.key !== "ArrowRight") return;
    event.preventDefault();
    const step = (event.shiftKey ? LARGE_STEP : STEP) * (event.key === "ArrowRight" ? 1 : -1) * direction;
    onResize(range.now + step);
  };
  const onPointerDown = (event: PointerEvent<HTMLDivElement>) => {
    if (event.button !== 0) return;
    event.preventDefault();
    event.currentTarget.setPointerCapture(event.pointerId);
    drag.current = { x: event.clientX, width: range.now };
  };
  const onPointerMove = (event: PointerEvent<HTMLDivElement>) => {
    if (!drag.current) return;
    onResize(drag.current.width + (event.clientX - drag.current.x) * direction);
  };
  const endDrag = (event: PointerEvent<HTMLDivElement>) => {
    drag.current = null;
    if (event.currentTarget.hasPointerCapture(event.pointerId)) event.currentTarget.releasePointerCapture(event.pointerId);
  };
  return (
    <div
      className="workspace-divider"
      data-ui="workspace-divider"
      data-variant={variant}
      role="separator"
      aria-orientation="vertical"
      aria-label={label}
      aria-controls={controls}
      aria-valuenow={range.now}
      aria-valuemin={range.min}
      aria-valuemax={range.max}
      aria-valuetext={`${range.now} pixels wide`}
      tabIndex={0}
      title={`${label}. Double-click to reset.`}
      onKeyDown={onKeyDown}
      onPointerDown={onPointerDown}
      onPointerMove={onPointerMove}
      onPointerUp={endDrag}
      onPointerCancel={endDrag}
      onLostPointerCapture={() => { drag.current = null; }}
      onDoubleClick={onReset}
    />
  );
}
