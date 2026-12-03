import { useEffect, useLayoutEffect, useRef, useState, type ReactNode } from "react";
import { createPortal } from "react-dom";
import * as Dialog from "@radix-ui/react-dialog";
import { copyText } from "../../lib/copyText";
import { useAnnotationStore } from "../../store/annotationStore";
import { useUiStore } from "../../store/uiStore";
import { MenuPortalContext } from "../ui/PointerContextMenu";
import type { PanelSlots } from "./AgentStage";
import { AnnotationContextMenu, type AnnotationMenuState } from "./AnnotationContextMenu";
import { AnnotationTrayView, useDesktopAnnotationDelivery } from "./AnnotationTray";
import { FileViewerView } from "./FileViewer";
import { FileTabsNotice, FileTabsReader } from "../../features/fileTabs/FileTabs";
import type { FileTabRoute } from "../../features/fileTabs/useFileTabRoute";
import { openFileInBrowser, probeFileContent, saveFileContent } from "../../api/client";
import { confirmDraftLeave, draftRecoveryAvailable, restoreDrafts, useDraftSummary, type FileDraft } from "../../features/fileTabs/drafts";
import { FileEditorLeaveGuard } from "../../features/fileTabs/FileEditorLeaveGuard";

// The transcript's reader workspace: the conversation's file tabs and the
// pending-annotation tray beside the conversation, or both inside Focus file
// (FS-03.R93–R95/R101–R102, TS-08.R127/R129/R142). The tab readers and the tray's
// delivery state live here, above the presentation branch, so moving between
// the forms never reads a file again, sends anything or drops a send in progress.
/** The agent's tracked-file list, shown as the reader's pinned first tab (FS-05.R20). */
export type FilesList = { open: boolean; setOpen: (open: boolean) => void; content: ReactNode };

export function ReaderWorkspace({ agentId, tabs, annotationsEnabled, sourceActive, panelSlots, filesList, onReturnFocus }: {
  agentId: string;
  /** The route's saved file tabs; absent where this surface opens no reader. */
  tabs?: FileTabRoute;
  annotationsEnabled: boolean;
  sourceActive: boolean;
  panelSlots?: PanelSlots;
  filesList?: FilesList;
  /** Focuses the conversation when Focus file closes without its trigger. */
  onReturnFocus: () => void;
}) {
  const file = tabs?.active ?? null;
  const listOpen = Boolean(filesList?.open);
  const owner = tabs?.owner ?? `conversation:${agentId}`;
  const draftSummary = useDraftSummary(owner);
  const [focusTarget, setFocusTarget] = useState<HTMLDivElement | null>(null);
  const delivery = useDesktopAnnotationDelivery(agentId, sourceActive);
  const drafts = useAnnotationStore((state) => state.bySource[agentId]?.length ?? 0);
  const collapsed = useAnnotationStore((state) => state.collapsedBySource[agentId] ?? false);
  const addAnnotation = useAnnotationStore((state) => state.add);
  const pushError = useUiStore((state) => state.pushError);
  const [focusRequested, setFocused] = useState(false);
  // Focus ends with the file; a later file opens beside the conversation.
  const focused = focusRequested && file !== null && !listOpen && panelSlots !== undefined;
  const changeFocus = async (next: boolean) => {
    if (next === focused) return;
    if (await confirmDraftLeave()) setFocused(next);
  };
  if (focusRequested && (file === null || listOpen)) setFocused(false);
  const [menu, setMenu] = useState<AnnotationMenuState | null>(null);
  const focusButton = useRef<HTMLButtonElement>(null);
  const restoreListFocus = useRef(false);
  const listVisible = useRef(listOpen);
  useLayoutEffect(() => { listVisible.current = listOpen; }, [listOpen]);

  useEffect(() => { void restoreDrafts(); }, []);

  const tray = annotationsEnabled && drafts > 0;
  const report = panelSlots?.report;
  useLayoutEffect(() => {
    report?.({ file: (file !== null || listOpen) && !focused, tray: !tray || focused ? "none" : collapsed ? "collapsed" : "expanded" });
  }, [report, file, listOpen, focused, tray, collapsed]);
  // Leaving the transcript (another agent tab, or the page) gives the stage
  // its space back; Focus file keeps this workspace mounted.
  useLayoutEffect(() => () => report?.({ file: false, tray: "none" }), [report]);

  // One stable place for the tab readers, whichever form shows the selected one.
  const readers = tabs && (tabs.tabs.length > 0 || listOpen) && (
    <FileTabsReader
      key={tabs.owner}
      tabs={tabs.tabs}
      active={file}
      jumps={tabs.jumps}
      listTab={filesList && { label: "Files", selected: listOpen, onSelect: async () => {
        if (!listOpen && await confirmDraftLeave()) {
          restoreListFocus.current = true;
          filesList.setOpen(true);
        }
      } }}
      restoreListFocus={restoreListFocus}
      renderList={filesList && ((strip) => (
        <aside className="file-viewer files-list-view" data-ui="file-viewer" data-variant={panelSlots ? "docked" : undefined} aria-label="Files">
          {strip}
          <header className="file-viewer-header" data-slot="header">
            <span className="file-viewer-path">Files this agent touched</span>
            <div className="file-viewer-actions" data-slot="actions">
              <button type="button" className="ad-button-secondary" onClick={() => {
                restoreListFocus.current = Boolean(file);
                filesList.setOpen(false);
                if (!file) onReturnFocus();
              }}>Close</button>
            </div>
          </header>
          <div className="file-viewer-body" data-slot="content">{filesList.content}</div>
        </aside>
      ))}
      onSelect={(id) => { filesList?.setOpen(false); tabs.select(id); }}
      onClose={tabs.close}
      onMove={tabs.move}
      onResolved={tabs.resolved}
      owner={tabs.owner}
      contextFor={() => agentId}
      probeFor={() => (path) => probeFileContent(agentId, path)}
      saveFor={() => (path, baseRevision, content) => saveFileContent(agentId, path, baseRevision, content)}
      openBrowserFor={(_tab, path) => openFileInBrowser(agentId, path)}
      onEmptied={onReturnFocus}
      target={focused ? focusTarget : panelSlots?.start || undefined}
      // The view is portalled into Focus file from here, outside the dialog's React
      // tree, so its own menus are pointed at the dialog explicitly.
      renderView={(reader, strip, tab) => (
        <MenuPortalContext.Provider value={focused ? focusTarget : null}>
          <FileViewerView
            reader={reader}
            tabs={strip}
            variant={focused ? "focused" : panelSlots ? "docked" : undefined}
            onClose={() => tabs.close(tab.id)}
            closeLabel={focused ? "Close file" : "Close"}
            onOpenFile={(link) => tabs.open(link)}
            onOpenInBrowser={(path) => openFileInBrowser(agentId, path)}
            onSelectionMenu={annotationsEnabled ? ({ x, y, text, draft, link }) => setMenu({
              x,
              y,
              label: "Annotate selection",
              copy: () => copyText(text, pushError),
              annotate: () => addAnnotation(agentId, draft),
              link,
              onOpenInBrowser: (path) => openFileInBrowser(agentId, path),
            }) : undefined}
            actions={focused
              ? <button type="button" className="ad-button-secondary" onClick={() => void changeFocus(false)}>Return to chat</button>
              : panelSlots && <button type="button" className="ad-button-secondary" ref={focusButton} onClick={() => void changeFocus(true)}>Focus file</button>}
          />
        </MenuPortalContext.Provider>
      )}
    />
  );
  const trayView = tray && <AnnotationTrayView delivery={delivery} />;
  const fileMenu = <AnnotationContextMenu menu={menu} onClose={() => setMenu(null)} />;

  return (
    <>
      <FileEditorLeaveGuard />
      {draftSummary.drafts.some((draft) => !draftRecoveryAvailable(draft)) && <p className="file-tabs-notice" role="alert">Some unsaved edits are not confirmed recoverable. Leaving may lose those changes.</p>}
      {draftSummary.drafts.length > 0 && <UnsavedEdits drafts={draftSummary.drafts} onOpen={(draft) => {
        tabs?.open({ path: draft.path, source: draft.source });
        setFocused(false);
      }} />}
      {tabs?.tabs.length === 0 && <FileTabsNotice />}
      {readers}
      {focused ? (
        <FocusFile
          drafts={tray ? drafts : 0}
          onClose={() => { void changeFocus(false); }}
          onCloseAutoFocus={() => requestAnimationFrame(() => {
            if (listVisible.current) return;
            if (focusButton.current) focusButton.current.focus();
            else onReturnFocus();
          })}
        >
          <div className="file-focus-reader" ref={setFocusTarget} />
          {trayView}
          {fileMenu}
        </FocusFile>
      ) : (
        <>
          {trayView && inSlot(trayView, panelSlots?.trayOverlay ? null : panelSlots?.end)}
          {fileMenu}
        </>
      )}
    </>
  );
}

export function UnsavedEdits({ drafts, onOpen, labelFor }: {
  drafts: FileDraft[];
  onOpen: (draft: FileDraft) => void;
  labelFor?: (draft: FileDraft) => string | undefined;
}) {
  const [expanded, setExpanded] = useState(false);
  if (drafts.length === 0) return null;
  return (
    <section className="file-tabs-notice" aria-label="Unsaved edits">
      <button type="button" className="ad-button-secondary" aria-expanded={expanded} onClick={() => setExpanded((value) => !value)}>
        {expanded ? "Hide unsaved edits" : `Unsaved edits (${drafts.length})`}
      </button>
      {expanded && <ul>
        {drafts.map((draft) => <li key={draft.key}>
          <button type="button" className="ad-button-secondary" onClick={() => onOpen(draft)}>
            {draft.path}{labelFor?.(draft) ? ` · ${labelFor(draft)}` : ""} · {draftRecoveryAvailable(draft) ? "recovery available" : "recovery not confirmed"}
          </button>
        </li>)}
      </ul>}
    </section>
  );
}

// A portal keeps the panel's React state, context and handlers while placing its
// box outside the card.
function inSlot(node: ReactNode, slot: HTMLElement | null | undefined) {
  return slot ? createPortal(node, slot) : node;
}

// Focus file: a viewport-fitted modal over the still-mounted conversation. Its
// menus mount inside it so they stay usable, and an open menu takes Escape
// before the modal does (FS-03.R94, TS-08.R129).
function FocusFile({ drafts, onClose, onCloseAutoFocus, children }: {
  drafts: number;
  onClose: () => void;
  onCloseAutoFocus: () => void;
  children: ReactNode;
}) {
  const [content, setContent] = useState<HTMLDivElement | null>(null);
  const [trayOpen, setTrayOpen] = useState(false);
  return (
    <Dialog.Root open onOpenChange={(open) => { if (!open) onClose(); }}>
      <Dialog.Portal>
        <Dialog.Overlay className="dialog-overlay" data-ui="dialog" data-slot="overlay" />
        <Dialog.Content
          ref={setContent}
          className="dialog-content file-focus"
          data-ui="dialog"
          data-slot="content"
          data-variant="default"
          aria-describedby={undefined}
          onEscapeKeyDown={(event) => { if (content?.querySelector(".context-menu")) event.preventDefault(); }}
          onCloseAutoFocus={(event) => { event.preventDefault(); onCloseAutoFocus(); }}
        >
          <Dialog.Title className="ad-visually-hidden">Focus file</Dialog.Title>
          <MenuPortalContext.Provider value={content}>
            <div className="file-focus-body" data-tray={drafts > 0 ? (trayOpen ? "open" : "closed") : undefined}>
              {drafts > 0 && (
                <button type="button" className="file-focus-tray-toggle ad-button-secondary" aria-expanded={trayOpen} onClick={() => setTrayOpen((open) => !open)}>
                  {trayOpen ? "Hide pending annotations" : `Pending annotations (${drafts})`}
                </button>
              )}
              {children}
            </div>
          </MenuPortalContext.Provider>
        </Dialog.Content>
      </Dialog.Portal>
    </Dialog.Root>
  );
}
