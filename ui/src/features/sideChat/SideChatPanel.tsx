import { useCallback, useEffect, useLayoutEffect, useRef, useState, type CSSProperties, type KeyboardEvent, type ReactNode } from "react";
import { useQueryClient } from "@tanstack/react-query";
import { archiveAgent, expectCreatedAgent, stopAgent } from "../../api/client";
import type { AgentState } from "../../api/types";
import { WorkspaceDivider } from "../../components/chat/WorkspaceDivider";
import { ConfirmDialog, IconButton } from "../../components/ui";
import { CloseIcon, ExpandIcon, MoreIcon, PlusIcon } from "../../components/ui/icons";
import type { Creation, SideChatLink } from "./api";
import { SideChatControls } from "./SideChatControls";
import { StartSideChat } from "./StartSideChat";
import { sideChatDesktopPath } from "./placement";
import { useSideChats } from "./useSideChats";

const MIN_WIDTH = 340;
const DEFAULT_WIDTH = 460;
type ChatAction = "promote" | "stop" | "archive";

// The panel beside the chat card (FS-25.R2): one header that names the chat and
// switches between them, then either that chat or the start screen.
export function SideChatPanel({ parent, agents, initialChild, renderChat, openChat, onClose, offline }: {
  parent: AgentState;
  agents: Record<string, AgentState>;
  initialChild?: string;
  renderChat: (chat: AgentState) => ReactNode;
  openChat: (id: string) => void;
  onClose: () => void;
  offline?: boolean;
}) {
  const panel = useRef<HTMLElement>(null);
  const nameButton = useRef<HTMLButtonElement>(null);
  const moreButton = useRef<HTMLButtonElement>(null);
  const client = useQueryClient();
  const { list, chats, selected, select } = useSideChats(parent.agent_id, agents, { paused: offline, initial: initialChild });
  const [wantsNew, setWantsNew] = useState(false);
  const [created, setCreated] = useState<Creation>();
  const [menu, setMenu] = useState<"chats" | "more">();
  const [target, setTarget] = useState<{ action: ChatAction; agent: AgentState; linkVersion: number }>();
  const [pending, setPending] = useState(false);
  const [error, setError] = useState("");
  const { range, setWidth } = usePanelWidth(panel);
  const closeMenu = useCallback(() => setMenu(undefined), []);
  const closeDialog = useCallback(() => setTarget(undefined), []);

  // A chat created here can arrive a moment before its live record does.
  const opening = created && !agents[created.child_agent_id] ? created : undefined;
  const starting = wantsNew || (!selected && !opening && list.isSuccess);
  const chat = starting || opening ? undefined : selected;
  const agent = chat?.agent;
  const dialog = target && agent && !offline && target.agent.agent_id === agent.agent_id
    && target.agent.generation === agent.generation
    && target.agent.side_chat?.link_version === agent.side_chat?.link_version
    && (target.action !== "stop" || agent.running) ? target : undefined;
  useEffect(() => {
    if (target && !dialog) setTarget(undefined);
  }, [target, dialog]);
  const createdBusy = created && agents[created.child_agent_id]?.state === "busy";
  useEffect(() => {
    if (createdBusy) setCreated(undefined);
  }, [createdBusy]);

  const show = (id: string) => {
    setWantsNew(false);
    setCreated(undefined);
    select(id);
  };
  const onCreated = (result: Creation) => {
    expectCreatedAgent({ agent: { agent_id: result.child_agent_id } });
    show(result.child_agent_id);
    setCreated(result);
    void list.refetch();
  };
  const confirm = async () => {
    if (!dialog || pending) return;
    setPending(true);
    setError("");
    try {
      if (dialog.action === "stop") await stopAgent(dialog.agent.agent_id, dialog.agent.generation || undefined);
      else if (dialog.action === "archive") await archiveAgent(dialog.agent.agent_id);
      setTarget(undefined);
      void list.refetch();
    } catch (failure) {
      setError(failure instanceof Error ? failure.message : String(failure));
    } finally {
      setPending(false);
    }
  };
  const ask = (action: ChatAction) => {
    if (!agent || pending) return;
    setError("");
    const refreshed = client.getQueryData<SideChatLink>(["side-chat-link", agent.agent_id]);
    setTarget({ action, agent, linkVersion: Math.max(refreshed?.link_version ?? 0, agent.side_chat?.link_version ?? 0) });
  };
  const title = opening ? opening.link?.agent?.name ?? "Side chat" : chat?.name ?? "New side chat";

  return <>
    <WorkspaceDivider variant="side-chat" label="Resize side chat" controls="side-chat-panel" range={range} direction={-1} onResize={setWidth} onReset={() => setWidth(null)} />
    <aside ref={panel} id="side-chat-panel" className="side-chat-panel" aria-label={`Side chat for ${parent.name}`} style={{ "--ad-side-chat-width": `${range.now}px` } as CSSProperties}>
      <header className="side-chat-header">
        <div className="side-chat-identity">
          <span className="side-chat-eyebrow"><span>Side chat for {parent.name}</span>{chat?.label && <span className="side-chat-state" data-tone={chat.kind}>{chat.label}</span>}</span>
          {chats.length > 0
            ? <button ref={nameButton} type="button" className="side-chat-name" aria-haspopup="menu" aria-expanded={menu === "chats"} title="Switch side chat" onClick={() => setMenu(menu === "chats" ? undefined : "chats")}><strong>{title}</strong><ExpandIcon /></button>
            : <strong className="side-chat-name">{title}</strong>}
        </div>
        {!starting && <IconButton type="button" aria-label="New side chat" title="New side chat" onClick={() => setWantsNew(true)}><PlusIcon /></IconButton>}
        {agent && <IconButton ref={moreButton} type="button" aria-label="More" title="More" aria-haspopup="menu" aria-expanded={menu === "more"} onClick={() => setMenu(menu === "more" ? undefined : "more")}><MoreIcon /></IconButton>}
        <IconButton type="button" aria-label="Close side chat" title="Close. It keeps working." onClick={onClose}><CloseIcon /></IconButton>
        {menu === "chats" && <PanelMenu label="Side chats" opener={nameButton.current} onClose={closeMenu}>
          {chats.map((item) => <button key={item.id} type="button" role="menuitemradio" aria-checked={item.id === chat?.id} tabIndex={-1} onClick={() => show(item.id)}>
            <span>{item.name}</span>{item.label && <span className="side-chat-state" data-tone={item.kind}>{item.label}</span>}
          </button>)}
          {list.hasNextPage && <button type="button" role="menuitem" tabIndex={-1} data-keep-open disabled={list.isFetchingNextPage} onClick={() => void list.fetchNextPage()}><span>Show more</span></button>}
          <hr />
          <button type="button" role="menuitem" tabIndex={-1} onClick={() => setWantsNew(true)}><PlusIcon /><span>New side chat</span></button>
        </PanelMenu>}
        {menu === "more" && agent && <PanelMenu label="Side chat actions" align="end" opener={moreButton.current} onClose={closeMenu}>
          <button type="button" role="menuitem" tabIndex={-1} onClick={() => openChat(agent.agent_id)}><span>Open as full page</span></button>
          <button type="button" role="menuitem" tabIndex={-1} disabled={offline} onClick={() => ask("promote")}><span>Promote to agent<small>Make it a separate agent on the project page</small></span></button>
          <hr />
          <button type="button" role="menuitem" tabIndex={-1} disabled={offline || !agent.running} onClick={() => ask("stop")}><span>Stop</span></button>
          <button type="button" role="menuitem" tabIndex={-1} disabled={offline} onClick={() => ask("archive")}><span>Archive</span></button>
        </PanelMenu>}
      </header>
      {list.isError && <p className="side-chat-notice" role="alert">Side chats could not be refreshed. {list.error.message} <button type="button" className="ad-button-secondary" onClick={() => void list.refetch()}>Retry</button></p>}
      {starting ? <StartSideChat parent={parent} onCreated={onCreated} disabled={offline} />
        : agent ? <>
          <SideChatControls key={agent.agent_id} agent={agent} parentName={parent.name} parentPath={sideChatDesktopPath} offline={offline}
            promotion={{ linkVersion: dialog?.action === "promote" ? dialog.linkVersion : undefined, onClose: closeDialog }} onPromoted={() => openChat(agent.agent_id)} />
          {created?.input_pending && <p className="side-chat-notice" role="status">{created.reason || "Your first message has not been delivered yet."}</p>}
          {renderChat(agent)}
        </>
        : (list.isPending || opening || chat) && <p className="side-chat-notice" role="status">{opening ? "Starting the side chat…" : "Loading side chats…"}</p>}
      <ConfirmDialog open={dialog?.action === "stop" || dialog?.action === "archive"} title={`${dialog?.action === "stop" ? "Stop" : "Archive"} ${dialog?.agent.name ?? "side chat"}?`} confirmLabel={dialog?.action === "stop" ? "Stop" : "Archive"}
        destructive pending={pending} onCancel={() => { if (!pending) setTarget(undefined); }} onConfirm={() => void confirm()}>
        <p>{dialog?.action === "stop" ? "This stops the side chat. You can resume it later." : "The conversation will be available in Archive."}</p>
        {error && <p className="form-error" role="alert">{error}</p>}
      </ConfirmDialog>
    </aside>
  </>;
}

function PanelMenu({ label, align = "start", opener, onClose, children }: { label: string; align?: "start" | "end"; opener: HTMLElement | null; onClose: () => void; children: ReactNode }) {
  const menu = useRef<HTMLDivElement>(null);
  const items = () => [...menu.current?.querySelectorAll<HTMLButtonElement>("button:not(:disabled)") ?? []];
  useEffect(() => {
    (menu.current?.querySelector<HTMLButtonElement>('[aria-checked="true"]') ?? items()[0])?.focus({ preventScroll: true });
  }, []);
  useEffect(() => {
    const outside = (event: PointerEvent) => {
      const target = event.target as Node;
      if (!menu.current?.contains(target) && !opener?.contains(target)) onClose();
    };
    window.addEventListener("pointerdown", outside);
    return () => window.removeEventListener("pointerdown", outside);
  }, [opener, onClose]);
  const onKeyDown = (event: KeyboardEvent) => {
    if (event.key === "Tab") return onClose();
    if (event.key === "Escape") {
      event.stopPropagation();
      onClose();
      opener?.focus();
      return;
    }
    const all = items();
    const at = all.indexOf(document.activeElement as HTMLButtonElement);
    const next = event.key === "ArrowDown" ? at + 1 : event.key === "ArrowUp" ? at - 1 : event.key === "Home" ? 0 : event.key === "End" ? all.length - 1 : undefined;
    if (next === undefined) return;
    event.preventDefault();
    all[(next + all.length) % all.length]?.focus();
  };
  return <div ref={menu} className="side-chat-menu" role="menu" aria-label={label} data-align={align} onKeyDown={onKeyDown}
    onClick={(event) => {
      const item = (event.target as HTMLElement).closest("button");
      if (!item || "keepOpen" in item.dataset) return;
      opener?.focus({ preventScroll: true });
      onClose();
    }}>{children}</div>;
}

// The requested width is kept apart from the one that fits now, so a wider
// window restores it.
function usePanelWidth(panel: { current: HTMLElement | null }) {
  const [width, setWidth] = useState<number | null>(null);
  const [space, setSpace] = useState(0);
  useLayoutEffect(() => {
    const row = panel.current?.parentElement;
    if (!row) return undefined;
    const measure = () => setSpace(row.clientWidth);
    measure();
    if (typeof ResizeObserver === "undefined") return undefined;
    const observer = new ResizeObserver(measure);
    observer.observe(row);
    return () => observer.disconnect();
  }, [panel]);
  const max = Math.max(MIN_WIDTH, Math.floor(space * 0.6));
  const wanted = width ?? (space ? Math.min(DEFAULT_WIDTH, Math.floor(space * 0.46)) : DEFAULT_WIDTH);
  return { range: { now: Math.round(Math.max(MIN_WIDTH, Math.min(wanted, max))), min: MIN_WIDTH, max }, setWidth };
}
