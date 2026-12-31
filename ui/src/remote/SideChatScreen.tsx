import { useState } from "react";
import { PlusIcon } from "../components/ui/icons";
import { StartSideChat } from "../features/sideChat/StartSideChat";
import { eligibleSideChatParent } from "../features/sideChat/placement";
import { useSideChats } from "../features/sideChat/useSideChats";
import type { AgentState } from "../api/types";
import { useConnection } from "./connection";
import { navigate } from "./router";

export function SideChatScreen({ parentId }: { parentId: string }) {
  const parent = useConnection((state) => state.agents[parentId]);
  return <section className="phone-screen phone-agent">
    <header className="phone-agent-header">
      <button type="button" className="ad-button-secondary" onClick={() => navigate(`/agent/${encodeURIComponent(parentId)}`, true)}>Back to parent</button>
      <h1>{parent ? `Side chats for ${parent.name}` : "Side chats"}</h1>
    </header>
    {parent && eligibleSideChatParent(parent) ? <SideChats parent={parent} /> : <p role="status">This parent is unavailable for a side chat.</p>}
  </section>;
}

function SideChats({ parent }: { parent: AgentState }) {
  const agents = useConnection((state) => state.agents);
  const offline = useConnection((state) => state.link !== "connected");
  const { list, chats, select } = useSideChats(parent.agent_id, agents, { paused: offline });
  const [wantsNew, setWantsNew] = useState(false);
  const starting = wantsNew || (list.isSuccess && !chats.length);
  const open = (id: string) => {
    select(id);
    navigate(`/agent/${encodeURIComponent(id)}`);
  };
  return <div className="side-chat-list">
    {list.isPending && <p role="status">Loading side chats…</p>}
    {list.isError && <p role="alert">Side chats could not be refreshed. {list.error.message} <button type="button" className="ad-button-secondary" onClick={() => void list.refetch()}>Retry</button></p>}
    {starting ? <>
      {chats.length > 0 && <button type="button" className="ad-button-secondary" onClick={() => setWantsNew(false)}>Back to side chats</button>}
      <StartSideChat parent={parent} phone disabled={offline} onCreated={(result) => open(result.child_agent_id)} />
    </> : <>
      {chats.map((chat) => <button key={chat.id} type="button" className="side-chat-list-item" onClick={() => open(chat.id)}>
        <strong>{chat.name}</strong>{chat.label && <span className="side-chat-state" data-tone={chat.kind}>{chat.label}</span>}
      </button>)}
      {list.hasNextPage && <button type="button" className="ad-button-secondary" disabled={list.isFetchingNextPage} onClick={() => void list.fetchNextPage()}>Show more</button>}
      {!list.isPending && <button type="button" className="ad-button-secondary side-chat-list-new" onClick={() => setWantsNew(true)}><PlusIcon />New side chat</button>}
    </>}
  </div>;
}
