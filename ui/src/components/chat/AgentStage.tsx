import { useCallback, useEffect, useId, useLayoutEffect, useRef, useState, type CSSProperties, type ReactNode } from "react";
import { allocateReader, fileShareFor, type Range, type ReaderRequest, type TrayPresence } from "./readerLayout";
import { WorkspaceDivider } from "./WorkspaceDivider";

/** What the transcript currently shows beside the card. */
export type ReaderOccupancy = { file: boolean; tray: TrayPresence };

/** Elements beside the full agent page's card that host the file viewer (start)
 *  and annotation tray (end) outside it (FS-12.R61), and the report that lets
 *  the stage allocate their widths. Without them both stay in the transcript's
 *  own grid, as the dashboard pane needs. */
export type PanelSlots = {
  start: HTMLElement | null;
  end: HTMLElement | null;
  report: (occupancy: ReaderOccupancy) => void;
};

// The card between two slots that host the file viewer and annotation tray
// outside it (FS-12.R61). The stage owns the reader workspace's proportions:
// the person's requested split, kept apart from the widths that fit right now,
// and the two dividers that change it (FS-03.R93/R96, TS-08.R128). The request
// lives as long as this page shows the same source workspace and is never
// stored; navigating to another agent restores the initial split. The archived
// page shares it.
export function AgentStage({ source, onSlots, children }: { source: string; onSlots: (slots: PanelSlots) => void; children: ReactNode }) {
  const stageRef = useRef<HTMLDivElement>(null);
  const [start, setStart] = useState<HTMLDivElement | null>(null);
  const [end, setEnd] = useState<HTMLDivElement | null>(null);
  const [occupancy, setOccupancy] = useState<ReaderOccupancy>({ file: false, tray: "none" });
  const [request, setRequest] = useState<ReaderRequest>({ fileShare: null, trayWidth: null });
  const [requestSource, setRequestSource] = useState(source);
  if (requestSource !== source) {
    setRequestSource(source);
    setRequest({ fileShare: null, trayWidth: null });
  }
  const [space, setSpace] = useState<{ stage: number; available: number; divider: number } | null>(null);
  const spaceRef = useRef(space);
  // A divider's width, remembered while none is mounted so docking can count
  // the dividers it would add.
  const dividerWidth = useRef(0);
  const ids = useId();
  const fileId = `${ids}-file`;
  const trayId = `${ids}-tray`;

  const report = useCallback((next: ReaderOccupancy) => {
    setOccupancy((current) => current.file === next.file && current.tray === next.tray ? current : next);
  }, []);

  // Available width is the stage less any collapsed strip; the allocation
  // subtracts the dividers it would show, so mounting one never changes the
  // decision that mounted it. One observer on the stage (and the strip) is the
  // only measurement.
  const measure = useCallback(() => {
    const stage = stageRef.current;
    if (!stage) return;
    const mounted = stage.querySelector<HTMLElement>(":scope > .workspace-divider");
    if (mounted) dividerWidth.current = mounted.getBoundingClientRect().width;
    const fixed = stage.dataset.tray === "collapsed" && end ? end.getBoundingClientRect().width : 0;
    const stageWidth = stage.clientWidth;
    const available = Math.floor(stageWidth - fixed);
    const divider = dividerWidth.current;
    // Compared outside the updater: this runs after every commit, and only a
    // real change may schedule another render.
    const current = spaceRef.current;
    if (current && current.stage === stageWidth && current.available === available && current.divider === divider) return;
    spaceRef.current = { stage: stageWidth, available, divider };
    setSpace(spaceRef.current);
  }, [end]);

  useLayoutEffect(measure);
  useEffect(() => {
    const stage = stageRef.current;
    if (!stage || typeof ResizeObserver === "undefined") return undefined;
    const observer = new ResizeObserver(measure);
    observer.observe(stage);
    if (end) observer.observe(end);
    return () => observer.disconnect();
  }, [measure, end]);

  const active = occupancy.file || occupancy.tray !== "none";
  const allocation = active && space ? allocateReader({ available: space.available, divider: space.divider, stage: space.stage, file: occupancy.file, tray: occupancy.tray, request }) : null;
  const tray = allocation?.tray ?? occupancy.tray;
  const fileRange = occupancy.file ? allocation?.file : null;
  const trayRange = allocation?.tray === "docked" ? allocation.trayWidth : null;
  useEffect(() => onSlots({ start, end, report }), [start, end, report, onSlots]);
  // Only measured allocation values are set inline; all static presentation
  // stays in the stylesheet (TS-08.R128).
  const style = allocation ? {
    "--ad-reader-file-width": allocation.file ? `${allocation.file.now}px` : undefined,
    "--ad-reader-tray-width": allocation.trayWidth ? `${allocation.trayWidth.now}px` : undefined,
  } as CSSProperties : undefined;

  return (
    <div className="chat-stage" ref={stageRef} style={style} data-file={occupancy.file ? "open" : undefined} data-tray={tray === "none" ? undefined : tray}>
      <div className="chat-side chat-side-start" id={fileId} ref={setStart} />
      {allocation && fileRange && (
        <WorkspaceDivider
          variant="file"
          label="Resize file and conversation"
          controls={fileId}
          range={fileRange}
          direction={1}
          onResize={(width) => setRequest((current) => ({ ...current, fileShare: fileShareFor(width, allocation) }))}
          onReset={() => setRequest((current) => ({ ...current, fileShare: null }))}
        />
      )}
      {children}
      {trayRange && (
        <WorkspaceDivider
          variant="annotations"
          label="Resize annotations and conversation"
          controls={trayId}
          range={trayRange}
          direction={-1}
          onResize={(width) => setRequest((current) => ({ ...current, trayWidth: clampTo(width, trayRange) }))}
          onReset={() => setRequest((current) => ({ ...current, trayWidth: null }))}
        />
      )}
      <div className="chat-side chat-side-end" id={trayId} ref={setEnd} />
    </div>
  );
}

function clampTo(width: number, range: Range) {
  return Math.max(range.min, Math.min(width, range.max));
}
