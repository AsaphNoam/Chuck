import { useId, useLayoutEffect, useRef, type KeyboardEvent } from "react";
import { useGlide } from "../ui/useGlide";

export interface RuntimeSliderProps {
  label: string;
  value: string;
  options: readonly { id: string; name: string; description?: string }[];
  open: boolean;
  onOpenChange: (open: boolean) => void;
  onSelect: (id: string) => void;
  /** A change is being applied: input waits, and keyboard focus stays put. */
  busy?: boolean;
  /** Choices can be read but not picked; `hint` says why. */
  locked?: boolean;
  hint?: string;
}

// One header setting folded to its current choice, which slides open sideways
// into every choice (FS-03.R140). Picking never folds it: only its own label,
// Escape, or opening another slider does, so the owner holds which one is open.
export function RuntimeSlider({ label, value, options, open, onOpenChange, onSelect, busy = false, locked = false, hint }: RuntimeSliderProps) {
  const group = useId();
  const toggle = useRef<HTMLButtonElement>(null);
  const track = useRef<HTMLDivElement>(null);
  const current = options.find((option) => option.id === value);
  const blocked = busy || locked;

  useGlide(track, value, open);

  useLayoutEffect(() => {
    const list = track.current;
    if (!open || !list) return;
    const revealSelection = () => {
      const choice = list.querySelector("input:checked")?.closest("label");
      if (!choice) return;
      const top = choice.offsetTop;
      const bottom = top + choice.offsetHeight;
      if (top < list.scrollTop) list.scrollTop = top;
      else if (bottom > list.scrollTop + list.clientHeight) list.scrollTop = bottom - list.clientHeight;
    };

    revealSelection();
    // The opening transition changes where choices wrap. Reveal again at the
    // final layout, scrolling only this track and leaving focus untouched.
    const animations = list.getAnimations?.({ subtree: true }) ?? [];
    if (!animations.length) return;
    let active = true;
    void Promise.allSettled(animations.map((animation) => animation.finished)).then(() => {
      if (active) revealSelection();
    });
    return () => { active = false; };
  }, [open]);

  const onKeyDown = (event: KeyboardEvent) => {
    if (event.key === "Escape" && open) {
      event.stopPropagation();
      onOpenChange(false);
      toggle.current?.focus();
    } else if (blocked && event.target instanceof HTMLInputElement && (event.key.startsWith("Arrow") || event.key === " ")) {
      event.preventDefault();
    }
  };

  return (
    <div className="runtime-slider" title={hint} onKeyDown={onKeyDown} onClick={() => { if (!open) onOpenChange(true); }}>
      <button
        ref={toggle}
        type="button"
        className="runtime-slider-label"
        aria-expanded={open}
        aria-label={`${label}: ${current?.name ?? value}`}
        onClick={(event) => { event.stopPropagation(); onOpenChange(!open); }}
      >{label}</button>
      {/* Folded choices are inert, so a click on the value reaches the slider and opens it. */}
      <div
        ref={track}
        className="runtime-slider-track"
        role="radiogroup"
        aria-label={label}
        aria-busy={busy}
        aria-disabled={locked || undefined}
        // A press on an input and a label's click can each move native focus.
        onMouseDownCapture={(event) => { if (busy) event.preventDefault(); }}
        onClickCapture={(event) => { if (busy) event.preventDefault(); }}
        {...(open ? {} : { inert: "" })}
      >
        {options.map((option) => {
          const chosen = option.id === value;
          return (
            <label key={option.id} className="runtime-slider-choice" data-choice={option.id} title={option.description || undefined}>
              {chosen && <span className="choice-pill runtime-slider-pill" />}
              <input type="radio" name={group} value={option.id} checked={chosen} aria-disabled={blocked || undefined} onChange={() => { if (!blocked) onSelect(option.id); }} />
              <span className="runtime-slider-name">{option.name}</span>
            </label>
          );
        })}
      </div>
    </div>
  );
}
