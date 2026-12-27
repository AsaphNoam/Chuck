import { useLayoutEffect, useRef, type RefObject } from "react";

const GLIDE_MS = 240;

// Slides a choice group's highlight from the previous choice to the new one.
// Each choice carries `data-choice`; the chosen one renders `.choice-pill`,
// absolutely filling it. Only a change between two choices on screen glides:
// first render, a replaced list and reduced motion place it directly.
export function useGlide(track: RefObject<HTMLElement>, value: string, enabled = true) {
  const previous = useRef(value);
  useLayoutEffect(() => {
    const before = previous.current;
    previous.current = value;
    if (!enabled || before === value || window.matchMedia?.("(prefers-reduced-motion: reduce)").matches) return;
    const choices = [...track.current!.querySelectorAll<HTMLElement>("[data-choice]")];
    const from = choices.find((choice) => choice.dataset.choice === before);
    const to = choices.find((choice) => choice.dataset.choice === value);
    const pill = to?.querySelector<HTMLElement>(".choice-pill");
    if (!from || !to || !pill?.animate) return;
    const dx = from.offsetLeft - to.offsetLeft;
    const dy = from.offsetTop - to.offsetTop;
    pill.animate(
      [
        { left: `${dx}px`, right: `${to.offsetWidth - from.offsetWidth - dx}px`, top: `${dy}px`, bottom: `${to.offsetHeight - from.offsetHeight - dy}px` },
        { left: "0px", right: "0px", top: "0px", bottom: "0px" },
      ],
      { duration: GLIDE_MS, easing: "cubic-bezier(0.3, 0.7, 0.2, 1)" },
    );
  }, [track, value, enabled]);
}
