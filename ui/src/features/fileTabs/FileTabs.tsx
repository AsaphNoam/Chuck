import { useEffect, useLayoutEffect, useRef, useState, type KeyboardEvent, type ReactNode } from "react";
import { createPortal } from "react-dom";
import { DndContext, MouseSensor, TouchSensor, closestCenter, useSensor, useSensors, type DragEndEvent } from "@dnd-kit/core";
import { SortableContext, horizontalListSortingStrategy, useSortable } from "@dnd-kit/sortable";
import { CSS } from "@dnd-kit/utilities";
import type { FileContent, FileProbe } from "../../api/types";
import { useFileReader, type FileReader } from "../../components/chat/FileViewer";
import { CloseIcon, MoveLeftIcon, MoveRightIcon } from "../../components/ui/icons";
import { pathKey, type FileTab } from "./model";
import { createReadLimiter, type ReadLimiter } from "./readLimiter";
import { fileTabs, flushFileTabs, useFileTabsStore } from "./store";
import { PointerContextMenu, type PointerMenuState } from "../../components/ui/PointerContextMenu";
import { pathActions } from "../../lib/linkActions";
import { useRevealInFinder } from "../../lib/revealInFinder";
import { useUiStore } from "../../store/uiStore";
import { confirmDraftLeave, draftPersistenceUnsafe, useDraftSummary } from "./drafts";

// The tabbed reader every surface shares (FS-03.R101–R102, TS-08.R142/R145).
// One host per tab visited while this owner is mounted keeps that tab's read,
// display mode and position; only the selected host renders. Restored tabs have
// no host, and so no read, until they are selected.

export type TabReaderProps = {
  tabs: FileTab[];
  active: FileTab | null;
  jumps: Record<string, number>;
  onSelect: (id: string) => void;
  onClose: (id: string) => void;
  onMove: (id: string, to: number) => void;
  onResolved?: (id: string, path: string) => void;
  /** The read context a tab's file comes from: the agent, or the room source. */
  contextFor: (tab: FileTab) => string;
  loadFor?: (tab: FileTab) => ((path: string) => Promise<FileContent>) | undefined;
  probeFor?: (tab: FileTab) => ((path: string) => Promise<FileProbe>) | undefined;
  saveFor?: (tab: FileTab) => ((path: string, baseRevision: string, content: string) => Promise<FileContent>) | undefined;
  owner?: string;
  openBrowserFor?: (tab: FileTab, path: string) => Promise<unknown>;
  /** Names a tab's room source where equal file names need telling apart. */
  sourceLabel?: (tab: FileTab) => string;
  /** Called after the final tab closes, to return focus to its surface. */
  onEmptied?: () => void;
  renderView: (reader: FileReader, strip: ReactNode, tab: FileTab) => ReactNode;
  /** Where the selected file's view is placed: inline when omitted, nowhere while null. */
  target?: HTMLElement | null;
  /**
   * Pinned, unsortable tabs for non-file views, such as the agent's Files list and
   * its Follow-ups. They stay at the right end while the files scroll (FS-03.R146).
   * Each renders its view, with the strip, while selected.
   */
  pinnedTabs?: PinnedTabSpec[];
  restoreListFocus?: { current: boolean };
  /** The host shows the shared notice where it stays visible, as the phone's closed File options would hide it. */
  hideNotice?: boolean;
  /** Keeps visible Move buttons, where a tab has no pointer menu or keyboard. */
  moveButtons?: boolean;
};

export type PinnedTabSpec = {
  key: string;
  label: string;
  icon: ReactNode;
  /** Open items behind this tab, shown even at zero (FS-23.R1). */
  count?: number;
  selected: boolean;
  onSelect: () => void;
  render: (strip: ReactNode) => ReactNode;
};

// How many notices are mounted: a tab-menu failure with none to show it goes to the toast.
let mountedNotices = 0;

/** A tab-menu failure shows in the shared notice, which each host keeps visible and
 *  which outlives a tab switch; with no notice mounted it falls back to the toast
 *  (FS-03.R138, INV §8). */
function reportTabMenuFailure(title: string, body: string) {
  if (mountedNotices > 0) fileTabs.reportFailure(title, body);
  else useUiStore.getState().pushError(title, body);
}

/** Shared saved-tab feedback, mounted by each owner surface even with no tabs. */
export function FileTabsNotice() {
  const notice = useFileTabsStore((state) => state.notice);
  const failure = useFileTabsStore((state) => state.failure);
  useEffect(() => {
    mountedNotices++;
    return () => { mountedNotices--; };
  }, []);
  return (
    <>
      {failure && (
        <p className="file-tabs-notice" role="alert">
          <span>{failure.title}: {failure.body}</span>
          <button type="button" className="ad-button-secondary" onClick={fileTabs.dismissFailure}>Dismiss</button>
        </p>
      )}
      {notice && (
        <p className="file-tabs-notice" role="status">
          <span>{notice}</span>
          <button type="button" className="ad-button-secondary" onClick={fileTabs.dismissNotice}>Dismiss</button>
        </p>
      )}
    </>
  );
}

export function FileTabsReader(props: TabReaderProps) {
  const { tabs, active, target } = props;
  const [limiter] = useState(createReadLimiter);
  const [visited, setVisited] = useState<string[]>([]);
  const open = new Set(tabs.map((tab) => tab.id));
  const hosted = visited.filter((id) => open.has(id));
  if (active && !hosted.includes(active.id)) hosted.push(active.id);
  if (hosted.length !== visited.length || hosted.some((id, i) => visited[i] !== id)) setVisited(hosted);

  useEffect(() => { limiter.select(active?.id ?? null); }, [limiter, active?.id]);
  // Switching tabs saves the leaving tab's place; leaving saves everything.
  useEffect(() => { flushFileTabs(); }, [active?.id]);
  useEffect(() => () => { limiter.clear(); flushFileTabs(); }, [limiter]);

  const restoreTabFocus = useRef(false);
  const close = (id: string) => {
    const perform = () => {
      restoreTabFocus.current = true;
      const last = tabs.length === 1;
      props.onClose(id);
      if (last) props.onEmptied?.();
    };
    if (props.owner && draftPersistenceUnsafe()) void confirmDraftLeave().then((allowed) => { if (allowed) perform(); });
    else perform();
  };
  const select = (id: string) => {
    if (props.owner && draftPersistenceUnsafe()) void confirmDraftLeave().then((allowed) => { if (allowed) props.onSelect(id); });
    else props.onSelect(id);
  };
  const place = useRef<StripPlace>({ selected: undefined, scroll: 0 });
  const strip = <TabStrip {...props} onClose={close} onSelect={select} restoreTabFocus={restoreTabFocus} place={place} />;
  const byId = new Map(tabs.map((tab) => [tab.id, tab]));
  const pinned = props.pinnedTabs?.find((tab) => tab.selected);
  const listSelected = Boolean(pinned);
  const list = pinned && target !== null ? pinned.render(strip) : null;
  return (
    <>
      {hosted.map((id) => (
        <TabHost key={id} tab={byId.get(id)!} selected={!listSelected && active?.id === id} props={props} limiter={limiter} strip={strip} target={target} />
      ))}
      {list && (target ? createPortal(list, target) : list)}
    </>
  );
}

function TabHost({ tab, selected, props, limiter, strip, target }: {
  tab: FileTab;
  selected: boolean;
  props: TabReaderProps;
  limiter: ReadLimiter;
  strip: ReactNode;
  target?: HTMLElement | null;
}) {
  const [initialView] = useState(() => fileTabs.view(tab.id));
  const reader = useFileReader({
    agentId: props.contextFor(tab),
    link: tab.line ? { path: tab.path, line: tab.line } : { path: tab.path },
    load: props.loadFor?.(tab),
    probe: props.probeFor?.(tab),
    selected: selected && target !== null,
    editor: props.owner && props.saveFor?.(tab) ? {
      identity: { owner: props.owner, source: tab.source, path: tab.path },
      save: (baseRevision, content) => props.saveFor!(tab)!(tab.path, baseRevision, content),
    } : undefined,
    onPathResolved: props.onResolved ? (path) => props.onResolved?.(tab.id, path) : undefined,
    initialView,
    jump: props.jumps[tab.id] ?? 0,
    onViewChange: (view) => fileTabs.setView(tab.id, view),
    schedule: (kind, start) => limiter.run(tab.id, kind, start),
    cancelPending: () => limiter.cancel(tab.id),
  });
  const { dropped, reload } = reader;
  useEffect(() => { if (selected && dropped) reload(); }, [selected, dropped, reload]);
  useEffect(() => () => limiter.cancel(tab.id), [limiter, tab.id]);
  // A target that has not mounted yet (Focus file opening) shows nothing for a frame.
  if (!selected || target === null) return null;
  const view = props.renderView(reader, strip, tab);
  return target ? createPortal(view, target) : <>{view}</>;
}

const reducedMotion = () => typeof window.matchMedia === "function" && window.matchMedia("(prefers-reduced-motion: reduce)").matches;
const fileName = (path: string) => path.split("/").filter(Boolean).pop() ?? path;

/** What a strip hands its successor: each selection mounts a new one inside the
 *  newly selected view, which carries on from here instead of jumping. */
type StripPlace = { selected: string | undefined; scroll: number };

const GLIDE = { duration: 240, easing: "cubic-bezier(0.3, 0.7, 0.2, 1)" };
const MOVE_KEYS = { left: "Alt or Option + Shift + Left arrow", right: "Alt or Option + Shift + Right arrow" };
const pinnedId = (key: string) => `pinned:${key}`;

function TabStrip({ tabs, active: activeFile, onSelect, onClose, onMove, sourceLabel, openBrowserFor, restoreTabFocus, restoreListFocus, owner, pinnedTabs = [], hideNotice, moveButtons, place }: TabReaderProps & { restoreTabFocus: { current: boolean }; place: { current: StripPlace } }) {
  // While a pinned tab is selected no file tab is.
  const selectedPinned = pinnedTabs.find((tab) => tab.selected);
  const active = selectedPinned ? null : activeFile;
  const drafts = useDraftSummary(owner ?? "").drafts;
  const [menu, setMenu] = useState<PointerMenuState | null>(null);
  const tabIds = JSON.stringify(tabs.map((tab) => tab.id));
  useEffect(() => setMenu(null), [active?.id, tabIds]);
  const revealInFinder = useRevealInFinder();
  const bar = useRef<HTMLDivElement>(null);
  const list = useRef<HTMLDivElement>(null);
  const glider = useRef<HTMLSpanElement>(null);
  const [focused, setFocused] = useState<string | null>(null);
  const pendingMove = useRef<string | null>(null);
  const lastMoved = useRef<string | null>(null);
  const dragged = useRef(false);
  const sensors = useSensors(
    useSensor(MouseSensor, { activationConstraint: { distance: 6 } }),
    useSensor(TouchSensor, { activationConstraint: { delay: 250, tolerance: 8 } }),
  );
  const activeIndex = tabs.findIndex((tab) => tab.id === active?.id);
  // Keyboard order follows the strip: the files, then the pinned tabs.
  const order = [...tabs.map((tab) => tab.id), ...pinnedTabs.map((tab) => pinnedId(tab.key))];
  const selectedId = active?.id ?? (selectedPinned && pinnedId(selectedPinned.key));
  const names = tabs.map((tab) => fileName(tab.path));
  const tabElement = (id: string | undefined) => [...(bar.current?.querySelectorAll<HTMLElement>("[data-tab-id]") ?? [])]
    .find((tab) => tab.dataset.tabId === id);
  const button = (id: string) => tabElement(id)?.querySelector<HTMLButtonElement>("[role=\"tab\"]");
  const reveal = (tab?: Element | null) => tab?.scrollIntoView?.({ block: "nearest", inline: "nearest" });
  const focusedMove = () => {
    const id = lastMoved.current;
    return id && button(id) === document.activeElement ? tabElement(id) : undefined;
  };

  // Remembers the scroll place and fades whichever edge hides more tabs.
  const onListScroll = () => {
    const element = list.current;
    if (!element) return;
    place.current.scroll = element.scrollLeft;
    element.toggleAttribute("data-more-before", element.scrollLeft > 1);
    element.toggleAttribute("data-more-after", element.scrollLeft < element.scrollWidth - element.clientWidth - 1);
  };
  useLayoutEffect(() => {
    const element = list.current!;
    element.scrollLeft = place.current.scroll;
    if (typeof ResizeObserver === "undefined") return undefined;
    let width = element.getBoundingClientRect().width;
    const observer = new ResizeObserver(() => {
      const nextWidth = element.getBoundingClientRect().width;
      if (nextWidth !== width) {
        width = nextWidth;
        reveal(focusedMove() ?? element.querySelector('.file-tab[data-state="active"]'));
      }
      onListScroll();
    });
    observer.observe(element);
    return () => observer.disconnect();
  }, []); // eslint-disable-line react-hooks/exhaustive-deps

  // Slides the folder shape from the previously selected tab. It travels in the
  // bar, not the scrolling list, so it can cross between files and pinned tabs.
  const glide = () => {
    const from = tabElement(place.current.selected);
    const to = tabElement(selectedId);
    const shape = to?.querySelector<HTMLElement>(".file-tab-shape");
    const moved = place.current.selected !== selectedId;
    place.current.selected = selectedId;
    if (!moved || !from || !to || !shape?.animate || reducedMotion()) return;
    const origin = bar.current!.getBoundingClientRect().left;
    const visible = list.current!.getBoundingClientRect();
    const span = (tab: HTMLElement) => {
      const box = tab.getBoundingClientRect();
      const scrolls = list.current!.contains(tab);
      const left = scrolls ? Math.min(Math.max(box.left, visible.left), visible.right) : box.left;
      const right = scrolls ? Math.max(Math.min(box.right, visible.right), visible.left) : box.right;
      return { left: `${left - origin}px`, width: `${Math.max(0, right - left)}px`, opacity: 1 };
    };
    glider.current!.getAnimations().forEach((animation) => animation.cancel());
    glider.current!.animate([span(from), span(to)], GLIDE);
    shape.animate([{ opacity: 0 }, { opacity: 0 }], GLIDE.duration);
  };

  // The selected tab, close control included, stays in view — again after the
  // strip's first layout settles — and a close hands focus to its neighbour.
  useLayoutEffect(() => {
    if (restoreListFocus?.current) {
      restoreListFocus.current = false;
      const selected = bar.current?.querySelector<HTMLButtonElement>('[role="tab"][aria-selected="true"]');
      selected?.focus({ preventScroll: true });
    }
    if (!active) {
      glide();
      onListScroll();
      return undefined;
    }
    const tab = button(active.id);
    if (!pendingMove.current) reveal(tabElement(active.id));
    glide();
    onListScroll();
    if (restoreTabFocus.current) {
      restoreTabFocus.current = false;
      tab?.focus({ preventScroll: true });
    }
    const frame = requestAnimationFrame(() => { if (!focusedMove()) reveal(tabElement(active.id)); });
    return () => cancelAnimationFrame(frame);
  }, [selectedId, activeIndex, tabs.length, restoreListFocus]); // eslint-disable-line react-hooks/exhaustive-deps

  // Menu and shortcut moves target the reordered node after React places it.
  useLayoutEffect(() => {
    const id = pendingMove.current;
    if (!id) return;
    pendingMove.current = null;
    lastMoved.current = id;
    button(id)?.focus({ preventScroll: true });
    reveal(tabElement(id));
    onListScroll();
  }, [tabIds]); // eslint-disable-line react-hooks/exhaustive-deps

  const moveWithFocus = (id: string, index: number) => {
    pendingMove.current = id;
    setFocused(id);
    onMove(id, index);
  };

  const openMenu = (tab: FileTab, index: number, at: { x: number; y: number; returnFocus?: HTMLElement }) => setMenu({
    ...at,
    actions: [
      { label: "Move left", description: MOVE_KEYS.left, disabled: index === 0, select: () => moveWithFocus(tab.id, index - 1) },
      { label: "Move right", description: MOVE_KEYS.right, disabled: index === tabs.length - 1, select: () => moveWithFocus(tab.id, index + 1) },
      ...pathActions(tab.path, reportTabMenuFailure, openBrowserFor ? (path) => openBrowserFor(tab, path) : undefined, revealInFinder),
    ],
  });

  const onKeyDown = (event: KeyboardEvent<HTMLButtonElement>, index: number) => {
    const file = tabs[index];
    const step = event.key === "ArrowRight" ? 1 : event.key === "ArrowLeft" ? -1 : 0;
    if (file && step && event.altKey && event.shiftKey) {
      event.preventDefault();
      if (tabs[index + step]) moveWithFocus(file.id, index + step);
      return;
    }
    if (file && (event.key === "ContextMenu" || (event.shiftKey && event.key === "F10"))) {
      event.preventDefault();
      const box = event.currentTarget.getBoundingClientRect();
      openMenu(file, index, { x: box.left, y: box.bottom, returnFocus: event.currentTarget });
      return;
    }
    if (file && event.key === "Delete") {
      event.preventDefault();
      onClose(file.id);
      return;
    }
    const to = step ? index + step : event.key === "Home" ? 0 : event.key === "End" ? order.length - 1 : null;
    if (to === null) return;
    event.preventDefault();
    const next = order[Math.max(0, Math.min(order.length - 1, to))];
    setFocused(next);
    button(next)?.focus();
  };

  const onDragEnd = ({ active: moved, over }: DragEndEvent) => {
    requestAnimationFrame(() => { dragged.current = false; });
    if (!over || moved.id === over.id) return;
    onMove(String(moved.id), tabs.findIndex((tab) => tab.id === over.id));
  };

  const firstTabbable = focused && order.includes(focused) ? focused : selectedId ?? order[0];
  return (
    <div className="file-tabs" data-ui="file-tabs">
      <div className="file-tabs-row">
        <DndContext sensors={sensors} collisionDetection={closestCenter} onDragStart={() => { dragged.current = true; }} onDragEnd={onDragEnd} onDragCancel={() => { dragged.current = false; }}>
          <SortableContext items={tabs.map((tab) => tab.id)} strategy={horizontalListSortingStrategy}>
            <div className="file-tabs-bar" role="tablist" aria-label="Open files" ref={bar}>
              <div className="file-tabs-list" ref={list} onScroll={onListScroll}
                // The scrollbar is hidden, so a plain mouse wheel scrolls the strip too.
                onWheel={(event) => { if (!event.deltaX && !event.shiftKey) event.currentTarget.scrollLeft += event.deltaY; }}>
                {tabs.map((tab, index) => {
                  const source = sourceLabel && names.filter((name) => name === names[index]).length > 1 ? sourceLabel(tab) : "";
                  return (
                    <SortableTab
                      key={tab.id}
                      tab={tab}
                      name={names[index]}
                      unsaved={drafts.some((draft) => pathKey(draft.path) === pathKey(tab.path) && (draft.source ?? "") === (tab.source ?? ""))}
                      source={source}
                      title={[tab.path, sourceLabel?.(tab)].filter(Boolean).join(" — ")}
                      selected={tab.id === active?.id}
                      tabbable={tab.id === firstTabbable}
                      onSelect={() => {
                        if (dragged.current) return;
                        if (tab.id !== active?.id && document.activeElement?.getAttribute("role") === "tab") restoreTabFocus.current = true;
                        onSelect(tab.id);
                      }}
                      onClose={() => onClose(tab.id)}
                      onContextMenu={(event) => {
                        event.preventDefault();
                        event.stopPropagation();
                        openMenu(tab, index, { x: event.clientX, y: event.clientY });
                      }}
                      onKeyDown={(event) => onKeyDown(event, index)}
                    />
                  );
                })}
              </div>
              {pinnedTabs.length > 0 && (
                <div className="file-tabs-pinned">
                  {pinnedTabs.map((pin, index) => (
                    <PinnedTab key={pin.key} pin={pin} tabbable={firstTabbable === pinnedId(pin.key)}
                      onKeyDown={(event) => onKeyDown(event, tabs.length + index)} />
                  ))}
                </div>
              )}
              <span className="file-tab-shape file-tabs-glider" aria-hidden="true" ref={glider} />
            </div>
          </SortableContext>
        </DndContext>
        {moveButtons && tabs.length > 1 && active && (
          <div className="file-tabs-move" role="group" aria-label="Move tab">
            <button type="button" className="file-tabs-icon" aria-label={`Move ${names[activeIndex]} left`} title="Move tab left" disabled={activeIndex <= 0} onClick={() => onMove(active.id, activeIndex - 1)}><MoveLeftIcon /></button>
            <button type="button" className="file-tabs-icon" aria-label={`Move ${names[activeIndex]} right`} title="Move tab right" disabled={activeIndex >= tabs.length - 1} onClick={() => onMove(active.id, activeIndex + 1)}><MoveRightIcon /></button>
          </div>
        )}
      </div>
      {!hideNotice && <FileTabsNotice />}
      <PointerContextMenu menu={menu} onClose={() => setMenu(null)} />
    </div>
  );
}

function PinnedTab({ pin, tabbable, onKeyDown }: { pin: PinnedTabSpec; tabbable: boolean; onKeyDown: (event: KeyboardEvent<HTMLButtonElement>) => void }) {
  return (
    <div className="file-tab file-tab-pinned" data-tab-id={pinnedId(pin.key)} data-state={pin.selected ? "active" : undefined}>
      {pin.selected && <span className="file-tab-shape" aria-hidden="true" />}
      <button type="button" role="tab" className="file-tab-select" aria-selected={pin.selected} aria-label={pin.count === undefined ? pin.label : `${pin.label}, ${pin.count} open`} title={pin.label} tabIndex={tabbable ? 0 : -1} onClick={pin.onSelect} onKeyDown={onKeyDown}>
        {pin.icon}
        <span className="file-tab-name">{pin.label}</span>
        {pin.count !== undefined && <span className="file-tab-count" data-empty={pin.count === 0 || undefined}>{pin.count}</span>}
      </button>
    </div>
  );
}

function SortableTab({ tab, name, unsaved, source, title, selected, tabbable, onSelect, onClose, onKeyDown, onContextMenu }: {
  tab: FileTab;
  name: string;
  unsaved: boolean;
  source: string;
  title: string;
  selected: boolean;
  tabbable: boolean;
  onSelect: () => void;
  onClose: () => void;
  onKeyDown: (event: KeyboardEvent<HTMLButtonElement>) => void;
  onContextMenu: React.MouseEventHandler<HTMLDivElement>;
}) {
  const { setNodeRef, listeners, transform, transition, isDragging } = useSortable({ id: tab.id });
  const label = `${name}${unsaved ? " · unsaved" : ""}${source ? ` (${source})` : ""}`;
  return (
    <div
      ref={setNodeRef}
      className="file-tab"
      data-tab-id={tab.id}
      onContextMenu={onContextMenu}
      data-state={selected ? "active" : undefined}
      data-dragging={isDragging ? "true" : undefined}
      // Neighbours slide aside during a drag, unless reduced motion is asked for.
      style={{ transform: CSS.Translate.toString(transform), transition: reducedMotion() ? undefined : transition }}
      {...listeners}
    >
      {selected && <span className="file-tab-shape" aria-hidden="true" />}
      <button type="button" role="tab" className="file-tab-select" aria-selected={selected} aria-keyshortcuts="Alt+Shift+ArrowLeft Alt+Shift+ArrowRight Delete" tabIndex={tabbable ? 0 : -1} title={title} onClick={onSelect} onKeyDown={onKeyDown}>
        <span className="file-tab-name">{name}</span>
        {unsaved && <span className="ad-visually-hidden"> · unsaved</span>}
        {source && <span className="file-tab-source">{source}</span>}
      </button>
      {unsaved && <span className="file-tab-unsaved" aria-hidden="true" />}
      <button type="button" className="file-tab-close" aria-label={`Close ${label}`} title={`Close ${label}`} tabIndex={-1} onClick={onClose}><CloseIcon /></button>
    </div>
  );
}
