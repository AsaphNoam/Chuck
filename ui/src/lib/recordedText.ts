// Elements that display something other than their recorded text carry it in
// `data-recorded-text` (FS-03.R131). Copy and annotation selection read the
// recorded value so a shown file name never replaces the sent mention.

/** The selected text with every recorded-text element replaced by its recorded
 *  value, so a selection covering a mention copies the full `@<path>`. */
export function recordedSelectionText(source: Range): string {
  // A selection that starts or ends inside a mention covers all of it.
  const range = source.cloneRange();
  const start = recordedHolder(range.startContainer), end = recordedHolder(range.endContainer);
  if (start) range.setStartBefore(start);
  if (end) range.setEndAfter(end);
  const fragment = range.cloneContents();
  for (const el of Array.from(fragment.querySelectorAll<HTMLElement>("[data-recorded-text]"))) {
    el.replaceWith(el.dataset.recordedText ?? "");
  }
  return fragment.textContent ?? "";
}

function recordedHolder(node: Node): HTMLElement | null {
  return (node instanceof Element ? node : node.parentElement)?.closest<HTMLElement>("[data-recorded-text]") ?? null;
}

/** Copy handler for a message host: rewrites the clipboard only when the
 *  selection touches a mention, otherwise leaves the native copy. */
export function copyRecordedSelection(event: { clipboardData: DataTransfer; preventDefault(): void }) {
  const selection = typeof window.getSelection === "function" ? window.getSelection() : null;
  if (!selection || selection.isCollapsed || selection.rangeCount === 0) return;
  const range = selection.getRangeAt(0);
  if (!touchesRecorded(range)) return;
  event.preventDefault();
  event.clipboardData.setData("text/plain", recordedSelectionText(range));
}

export function touchesRecorded(range: Range): boolean {
  return Boolean(recordedHolder(range.startContainer) || recordedHolder(range.endContainer))
    || range.cloneContents().querySelector("[data-recorded-text]") !== null;
}
