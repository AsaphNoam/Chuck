// Elements that display something other than their recorded text carry it in
// `data-recorded-text` (FS-03.R131). Copy and annotation selection read the
// recorded value so a shown file name never replaces the sent mention.

/** The selected text with every recorded-text element replaced by its recorded
 *  value, so a selection covering a mention copies the full `@<path>`. The
 *  text around each mention is the browser's own selection serialization, so
 *  message breaks survive and hidden controls stay out (SHARED-MENTION-COPY-1). */
export function recordedSelectionText(selection: Selection): string {
  const source = selection.getRangeAt(0);
  // A selection that starts or ends inside a mention covers all of it.
  const range = source.cloneRange();
  const start = recordedHolder(range.startContainer), end = recordedHolder(range.endContainer);
  if (start) range.setStartBefore(start);
  if (end) range.setEndAfter(end);
  const common = range.commonAncestorContainer;
  const scope = common instanceof Element ? common : common.parentElement;
  const holders = Array.from(scope?.querySelectorAll<HTMLElement>("[data-recorded-text]") ?? [])
    .filter((el) => range.intersectsNode(el) && !el.parentElement?.closest("[data-recorded-text]"));
  const native = (from: Range) => {
    if (from.collapsed) return "";
    selection.removeAllRanges();
    selection.addRange(from);
    return selection.toString();
  };
  let text = "";
  try {
    const segment = range.cloneRange();
    for (const holder of holders) {
      segment.setEndBefore(holder);
      text += native(segment) + (holder.dataset.recordedText ?? "");
      segment.setStartAfter(holder);
      segment.setEnd(range.endContainer, range.endOffset);
    }
    text += native(segment);
  } finally {
    selection.removeAllRanges();
    selection.addRange(source);
  }
  return text;
}

function recordedHolder(node: Node): HTMLElement | null {
  return (node instanceof Element ? node : node.parentElement)?.closest<HTMLElement>("[data-recorded-text]") ?? null;
}

/** Copy handler for a message host: rewrites the clipboard only when the
 *  selection touches a mention, otherwise leaves the native copy. */
export function copyRecordedSelection(event: { clipboardData: DataTransfer; preventDefault(): void }) {
  const selection = typeof window.getSelection === "function" ? window.getSelection() : null;
  if (!selection || selection.isCollapsed || selection.rangeCount === 0) return;
  if (!touchesRecorded(selection.getRangeAt(0))) return;
  event.preventDefault();
  event.clipboardData.setData("text/plain", recordedSelectionText(selection));
}

export function touchesRecorded(range: Range): boolean {
  return Boolean(recordedHolder(range.startContainer) || recordedHolder(range.endContainer))
    || range.cloneContents().querySelector("[data-recorded-text]") !== null;
}
