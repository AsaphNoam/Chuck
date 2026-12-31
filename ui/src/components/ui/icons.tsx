import type { SVGProps } from "react";

// Inline action icons (FS-02.R67, TS-08.R89). They inherit `currentColor` and are decorative:
// the button that holds one carries the accessible name and tooltip.
function Icon({ children, ...props }: SVGProps<SVGSVGElement>) {
  return (
    <svg className="ad-icon" viewBox="0 0 16 16" width="16" height="16" fill="none" stroke="currentColor" strokeWidth="1.75" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true" focusable="false" {...props}>
      {children}
    </svg>
  );
}

export function SendIcon() {
  return <Icon><path d="M8 13V3M3.5 7.5 8 3l4.5 4.5" /></Icon>;
}

export function BackIcon() {
  return <Icon><path d="M13 8H3m4-4L3 8l4 4" /></Icon>;
}

export function StopIcon() {
  return <Icon><rect x="4" y="4" width="8" height="8" rx="1" fill="currentColor" stroke="none" /></Icon>;
}

export function CollapseIcon() {
  return <Icon><path d="M4 10 8 6l4 4" /></Icon>;
}

export function ExpandIcon() {
  return <Icon><path d="M4 6l4 4 4-4" /></Icon>;
}

export function GripIcon() {
  return <Icon fill="currentColor" stroke="none"><circle cx="6" cy="4" r="1.1" /><circle cx="10" cy="4" r="1.1" /><circle cx="6" cy="8" r="1.1" /><circle cx="10" cy="8" r="1.1" /><circle cx="6" cy="12" r="1.1" /><circle cx="10" cy="12" r="1.1" /></Icon>;
}

export function PaperclipIcon() {
  return <Icon><path d="M13.5 7.5 8.2 12.8a3.25 3.25 0 0 1-4.6-4.6l5.6-5.6a2.15 2.15 0 0 1 3.05 3.05L6.6 11.3a1.05 1.05 0 0 1-1.5-1.5l5-5" /></Icon>;
}

export function FileIcon() {
  return <Icon><path d="M9.5 2H4v12h8V4.5zM9.5 2v3H12M6 9h4m-4 2.5h4" /></Icon>;
}

export function BookmarkIcon() {
  return <Icon><path d="M4.5 2.5h7v11L8 10.8l-3.5 2.7z" /></Icon>;
}

export function CommandIcon() {
  return <Icon><path d="m3.5 5 3 3-3 3m5 0h4" /></Icon>;
}

export function PauseIcon() {
  return <Icon><path d="M6 3.5v9m4-9v9" /></Icon>;
}

export function RoomIcon() {
  return <Icon><path d="M2.5 2.5h11v8.5H6l-3.5 3z" /></Icon>;
}

/** Two overlapping speech bubbles: a conversation beside the main one. */
export function SideChatIcon() {
  return <Icon strokeWidth="1.5"><path d="M5.5 9H5l-2.5 2V9H2V2.5h9.5V5" /><path d="M7 7.5h7V13h-.8v1.8L11 13H7z" /></Icon>;
}

export function PlusIcon() {
  return <Icon><path d="M8 3v10M3 8h10" /></Icon>;
}

export function MoreIcon() {
  return <Icon fill="currentColor" stroke="none"><circle cx="3" cy="8" r="1.3" /><circle cx="8" cy="8" r="1.3" /><circle cx="13" cy="8" r="1.3" /></Icon>;
}

export function PulseIcon() {
  return <Icon strokeWidth="1.5"><path d="M1 8h3l2-4 3 8 2-4h4" /></Icon>;
}

export function GridIcon() {
  return <Icon strokeWidth="1.5"><rect x="2.5" y="2.5" width="4.5" height="4.5" rx="1" /><rect x="9" y="2.5" width="4.5" height="4.5" rx="1" /><rect x="2.5" y="9" width="4.5" height="4.5" rx="1" /><rect x="9" y="9" width="4.5" height="4.5" rx="1" /></Icon>;
}


export function CollapseAllIcon() {
  return <Icon><path d="M4 8.5 8 4.5l4 4M4 12.5l4-4 4 4" /></Icon>;
}

export function CloseIcon() {
  return <Icon><path d="m4.5 4.5 7 7m0-7-7 7" /></Icon>;
}

export function CopyIcon() {
  return <Icon><rect x="5.5" y="5.5" width="8" height="8" rx="1.5" /><path d="M10.5 3.5v-.5a1 1 0 0 0-1-1h-6a1 1 0 0 0-1 1v6a1 1 0 0 0 1 1h.5" /></Icon>;
}

export function CheckIcon() {
  return <Icon><path d="m3.5 8.5 3 3 6-7" /></Icon>;
}

export function ForkIcon() {
  return <Icon><circle cx="4.5" cy="3.5" r="1.5" /><circle cx="11.5" cy="3.5" r="1.5" /><circle cx="4.5" cy="12.5" r="1.5" /><path d="M4.5 5v6M11.5 5v1a2.5 2.5 0 0 1-2.5 2.5H7A2.5 2.5 0 0 0 4.5 11" /></Icon>;
}

export function PencilIcon() {
  return <Icon><path d="M10.5 3.5 12.5 5.5M3 13l.5-2.5 7-7 2 2-7 7z" /></Icon>;
}

export function MoveLeftIcon() {
  return <Icon><path d="M10 4 6 8l4 4" /></Icon>;
}

export function MoveRightIcon() {
  return <Icon><path d="m6 4 4 4-4 4" /></Icon>;
}

export function EyeIcon() {
  return <Icon><path d="M1.5 8S4 3.5 8 3.5 14.5 8 14.5 8 12 12.5 8 12.5 1.5 8 1.5 8z" /><circle cx="8" cy="8" r="2" /></Icon>;
}

export function CodeIcon() {
  return <Icon><path d="M5.5 4.5 2 8l3.5 3.5M10.5 4.5 14 8l-3.5 3.5" /></Icon>;
}

export function IndentIcon() {
  return <Icon><path d="M2.5 4h11M5.5 8h8M5.5 12h8M2.5 7v2" /></Icon>;
}

export function MaximizeIcon() {
  return <Icon><path d="M9.5 2.5h4v4M6.5 13.5h-4v-4M13.5 2.5 9 7M2.5 13.5 7 9" /></Icon>;
}

export function MinimizeIcon() {
  return <Icon><path d="M13.5 6.5h-4v-4M2.5 9.5h4v4M9.5 6.5l4-4M6.5 9.5l-4 4" /></Icon>;
}

export function TableIcon() {
  return <Icon strokeWidth="1.5"><rect x="2.5" y="3" width="11" height="10" rx="1.5" /><path d="M2.5 6.5h11M2.5 9.75h11M6.5 6.5V13" /></Icon>;
}

export function TaskIcon() {
  return <Icon><rect x="2.5" y="2.5" width="11" height="11" rx="2" /><path d="m5.5 8 2 2 3.5-4" /></Icon>;
}

export function PipelineIcon() {
  return <Icon><circle cx="4" cy="4" r="1.5" /><circle cx="12" cy="12" r="1.5" /><path d="M5.5 4H9a2 2 0 0 1 2 2v4.5" /></Icon>;
}

export function FolderIcon() {
  return <Icon strokeWidth="1.5"><path d="M2 4.5a1 1 0 0 1 1-1h3.2l1.5 1.7H13a1 1 0 0 1 1 1V12a1 1 0 0 1-1 1H3a1 1 0 0 1-1-1z" /></Icon>;
}

export function ImageIcon() {
  return <Icon strokeWidth="1.5"><rect x="2.5" y="3" width="11" height="10" rx="1" /><path d="m3 11.5 3.2-3.3 2.3 2.3L10 9l3 3" /></Icon>;
}

export function RefreshIcon() {
  return <Icon strokeWidth="1.5"><path d="M13 8a5 5 0 1 1-1.5-3.5M13 2.5V5h-2.5" /></Icon>;
}
