import type { KeyboardEvent } from "react";

export function handleAnnotationShortcut(
  event: KeyboardEvent<HTMLDivElement>,
  pending: boolean,
  submit: () => void,
) {
  if (
    event.defaultPrevented || !(event.target instanceof HTMLTextAreaElement) ||
    event.key !== "Enter" || !event.metaKey || event.altKey || event.ctrlKey || event.shiftKey ||
    event.nativeEvent.isComposing || event.keyCode === 229
  ) return;

  event.preventDefault();
  event.stopPropagation();
  if (!pending && !event.repeat) submit();
}
