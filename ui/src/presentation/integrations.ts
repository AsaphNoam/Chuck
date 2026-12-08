import type { CSSProperties } from "react";
import type { PresentationColors } from "./resolveColors";

type SyntaxStyles = Record<string, CSSProperties>;

// Action and state accents are defined for the main canvas. Bring them into
// the technical foreground range before using them as text on dark code.
function syntaxAccent(token: string): string {
  return `color-mix(in srgb, var(${token}), var(--ad-technical-text) 45%)`;
}

export const syntaxTheme: SyntaxStyles = {
  'code[class*="language-"]': {
    color: "var(--ad-technical-text)",
    background: "var(--ad-technical-background)",
    fontFamily: "var(--ad-font-mono)",
  },
  'pre[class*="language-"]': {
    color: "var(--ad-technical-text)",
    background: "var(--ad-technical-background)",
    fontFamily: "var(--ad-font-mono)",
  },
  comment: { color: "var(--ad-technical-muted)" },
  punctuation: { color: "var(--ad-technical-muted)" },
  property: { color: "var(--ad-highlight-foreground)" },
  tag: { color: syntaxAccent("--ad-state-error") },
  boolean: { color: syntaxAccent("--ad-action-primary") },
  number: { color: syntaxAccent("--ad-action-primary") },
  string: { color: syntaxAccent("--ad-state-done") },
  operator: { color: syntaxAccent("--ad-action-secondary") },
  keyword: { color: syntaxAccent("--ad-action-secondary") },
  function: { color: "var(--ad-highlight-foreground)" },
};

export const diffTheme = {
  variables: {
    light: {
      diffViewerBackground: "var(--ad-technical-background)",
      diffViewerColor: "var(--ad-technical-text)",
      addedBackground: "color-mix(in srgb, var(--ad-state-done) 24%, var(--ad-technical-background))",
      addedColor: "var(--ad-technical-text)",
      removedBackground: "color-mix(in srgb, var(--ad-state-error) 24%, var(--ad-technical-background))",
      removedColor: "var(--ad-technical-text)",
      wordAddedBackground: "color-mix(in srgb, var(--ad-state-done) 46%, var(--ad-technical-surface))",
      wordRemovedBackground: "color-mix(in srgb, var(--ad-state-error) 46%, var(--ad-technical-surface))",
      addedGutterBackground: "var(--ad-technical-surface)",
      removedGutterBackground: "var(--ad-technical-surface)",
      gutterBackground: "var(--ad-technical-surface)",
      gutterBackgroundDark: "var(--ad-technical-background)",
      highlightBackground: "var(--ad-technical-surface)",
      highlightGutterBackground: "var(--ad-technical-surface)",
      codeFoldGutterBackground: "var(--ad-technical-surface)",
      codeFoldBackground: "var(--ad-technical-surface)",
      emptyLineBackground: "var(--ad-technical-background)",
      gutterColor: "var(--ad-technical-muted)",
      addedGutterColor: "var(--ad-state-done)",
      removedGutterColor: "var(--ad-state-error)",
      codeFoldContentColor: "var(--ad-technical-muted)",
      diffViewerTitleBackground: "var(--ad-technical-surface)",
      diffViewerTitleColor: "var(--ad-technical-text)",
      diffViewerTitleBorderColor: "var(--ad-border-default)",
    },
  },
  line: { fontFamily: "var(--ad-font-mono)" },
  lineNumber: { cursor: "pointer" },
  contentText: { fontFamily: "var(--ad-font-mono)" },
};

export function xtermTheme(colors: PresentationColors) {
  return {
    background: colors.background,
    foreground: colors.foreground,
    cursor: colors.accent,
    cursorAccent: colors.background,
    selectionBackground: colors.selection,
    black: colors.background,
    brightBlack: colors.muted,
    red: colors.error,
    brightRed: colors.error,
    green: colors.success,
    brightGreen: colors.success,
    yellow: colors.accent,
    brightYellow: colors.accent,
    blue: colors.selection,
    brightBlue: colors.selection,
    magenta: colors.accent,
    brightMagenta: colors.accent,
    cyan: colors.selection,
    brightCyan: colors.selection,
    white: colors.foreground,
    brightWhite: colors.foreground,
  };
}

// Mermaid resolves its own colors while generating markup, so the adapter feeds it computed
// core values rather than `var(--ad-*)` references (TS-08.R13/R40).
export function mermaidTheme(colors: PresentationColors) {
  return {
    background: colors.background,
    mainBkg: colors.surface,
    primaryColor: colors.surface,
    primaryTextColor: colors.foreground,
    primaryBorderColor: colors.line,
    secondaryColor: colors.background,
    secondaryTextColor: colors.foreground,
    secondaryBorderColor: colors.line,
    tertiaryColor: colors.background,
    tertiaryTextColor: colors.foreground,
    tertiaryBorderColor: colors.line,
    nodeBorder: colors.line,
    clusterBkg: colors.background,
    clusterBorder: colors.line,
    lineColor: colors.muted,
    textColor: colors.foreground,
    titleColor: colors.foreground,
    labelTextColor: colors.foreground,
    edgeLabelBackground: colors.background,
    noteBkgColor: colors.surface,
    noteTextColor: colors.foreground,
    noteBorderColor: colors.line,
    actorBkg: colors.surface,
    actorBorder: colors.line,
    actorTextColor: colors.foreground,
    signalColor: colors.muted,
    signalTextColor: colors.foreground,
    altBackground: colors.surface,
    errorBkgColor: colors.error,
    errorTextColor: colors.foreground,
    fontFamily: colors.fontFamily,
  };
}
