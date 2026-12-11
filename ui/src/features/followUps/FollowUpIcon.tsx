export type FollowUpIconName =
  | "bookmark"
  | "chevron"
  | "close"
  | "plus"
  | "edit"
  | "check"
  | "reopen"
  | "retry"
  | "warning"
  | "error"
  | "file"
  | "events"
  | "send"
  | "sparkle"
  | "external"
  | "archive"
  | "trash"
  | "info"

const paths: Record<FollowUpIconName, string> = {
  bookmark: "M6 4h12a1 1 0 0 1 1 1v15l-7-4-7 4V5a1 1 0 0 1 1-1Z",
  chevron: "m7 10 5 5 5-5",
  close: "m6 6 12 12M6 18 18 6",
  plus: "M12 5v14M5 12h14",
  edit: "m4 20 4-1L19 8l-3-3L5 16zM13.5 7.5l3 3",
  check: "m5 12.5 4.5 4.5L19 7.5",
  reopen: "M4 12a8 8 0 1 1 2.3 5.6M4 17V12h5",
  retry: "M20 12a8 8 0 1 1-2.3-5.6M20 7v5h-5",
  warning: "M12 3 2.5 19.5h19L12 3Zm0 6v4.5m0 3h.01",
  error: "M12 21a9 9 0 1 0 0-18 9 9 0 0 0 0 18Zm0-13v4.5m0 3h.01",
  file: "M14 3H6v18h12V7zM14 3v5h5M9 13h6m-6 4h4",
  events: "M4 6h16M4 12h11M4 18h7",
  send: "M5 12h14m-6-6 6 6-6 6",
  sparkle: "M12 3l1.8 5.2L19 10l-5.2 1.8L12 17l-1.8-5.2L5 10l5.2-1.8L12 3Z",
  external: "M14 4h6v6m0-6-9 9m6 0v6a1 1 0 0 1-1 1H5a1 1 0 0 1-1-1V8a1 1 0 0 1 1-1h6",
  archive: "M3 5h18v4H3zM5 9v10h14V9M10 13h4",
  trash: "M4 7h16m-2 0-1 13H7L6 7m3-3h6v3H9z",
  info: "M12 21a9 9 0 1 0 0-18 9 9 0 0 0 0 18Zm0-10v5m0-8h.01",
}

export function FuIcon({
  name,
  size = 15,
  className = "",
}: {
  name: FollowUpIconName
  size?: number
  className?: string
}) {
  return (
    <svg
      width={size}
      height={size}
      viewBox="0 0 24 24"
      fill="none"
      stroke="currentColor"
      strokeWidth="1.65"
      strokeLinecap="round"
      strokeLinejoin="round"
      aria-hidden="true"
      className={className}
    >
      <path d={paths[name]} />
    </svg>
  )
}
