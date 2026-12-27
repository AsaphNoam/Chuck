import { useId, useLayoutEffect, useRef, type KeyboardEvent } from "react";

const GLIDE_MS = 240;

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
  const previous = useRef(value);
  const current = options.find((option) => option.id === value);
  const blocked = busy || locked;

  // The highlight glides from the previous choice while the choices are open.
  useLayoutEffect(() => {
    const before = previous.current;
    previous.current = value;
    if (!open || before === value || window.matchMedia?.("(prefers-reduced-motion: reduce)").matches) return;
    const choices = [...track.current!.querySelectorAll<HTMLElement>(".runtime-slider-choice")];
    const from = choices.find((choice) => choice.dataset.choice === before);
    const to = choices.find((choice) => choice.dataset.choice === value);
    const pill = to?.querySelector<HTMLElement>(".runtime-slider-pill");
    if (!from || !to || !pill?.animate) return;
    const dx = from.offsetLeft - to.offsetLeft;
    const dy = from.offsetTop - to.offsetTop;
    pill.animate(
      [{ left: `${dx}px`, right: `${to.offsetWidth - from.offsetWidth - dx}px`, top: `${dy}px`, bottom: `${-dy}px` }, { left: "0px", right: "0px", top: "0px", bottom: "0px" }],
      { duration: GLIDE_MS, easing: "cubic-bezier(0.3, 0.7, 0.2, 1)" },
    );
  }, [value, open]);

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
      <div ref={track} className="runtime-slider-track" role="radiogroup" aria-label={label} aria-busy={busy} aria-disabled={locked || undefined} {...(open ? {} : { inert: "" })}>
        {options.map((option) => {
          const chosen = option.id === value;
          return (
            <label key={option.id} className="runtime-slider-choice" data-choice={option.id} title={option.description || undefined}>
              {chosen && <span className="runtime-slider-pill" />}
              <input type="radio" name={group} value={option.id} checked={chosen} aria-disabled={blocked || undefined} onChange={() => { if (!blocked) onSelect(option.id); }} />
              <span className="runtime-slider-name">{option.name}</span>
            </label>
          );
        })}
      </div>
    </div>
  );
}
