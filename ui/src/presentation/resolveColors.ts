export const presentationColorTokens = {
  background: "--ad-technical-background",
  surface: "--ad-technical-surface",
  foreground: "--ad-technical-text",
  muted: "--ad-technical-muted",
  accent: "--ad-brand-accent",
  selection: "--ad-action-secondary",
  success: "--ad-state-done",
  error: "--ad-state-error",
  line: "--ad-border-default",
  fontFamily: "--ad-font-mono",
} as const;

export type PresentationColors = Record<keyof typeof presentationColorTokens, string>;

export function resolvePresentationColors(element: Element = document.documentElement): PresentationColors {
  const style = getComputedStyle(element);
  return Object.fromEntries(
    Object.entries(presentationColorTokens).map(([name, token]) => [name, style.getPropertyValue(token).trim()]),
  ) as PresentationColors;
}

export function observePresentationColors(
  element: Element,
  onChange: (colors: PresentationColors) => void,
): () => void {
  const observer = new MutationObserver(() => {
    onChange(resolvePresentationColors(element));
  });
  observer.observe(document.documentElement, {
    attributes: true,
    attributeFilter: ["data-skin"],
  });
  return () => observer.disconnect();
}
