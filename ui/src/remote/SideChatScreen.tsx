import { SideChatPicker } from "../features/sideChat/SideChatPicker";
import { eligibleSideChatParent } from "../features/sideChat/placement";
import { useConnection } from "./connection";
import { navigate } from "./router";

export function SideChatScreen({ parentId }: { parentId: string }) {
  const agents = useConnection((state) => state.agents);
  const offline = useConnection((state) => state.link !== "connected");
  const parent = agents[parentId];
  return <section className="phone-screen phone-agent">
    <header className="phone-agent-header">
      <button type="button" className="ad-button-secondary" onClick={() => navigate(`/agent/${encodeURIComponent(parentId)}`, true)}>Back to parent</button>
      <h1>Side Chat{parent && ` for ${parent.name}`}</h1>
    </header>
    {parent && eligibleSideChatParent(parent)
      ? <SideChatPicker parent={parent} agents={agents} phone disabled={offline} openChild={(id) => navigate(`/agent/${encodeURIComponent(id)}`)} />
      : <p role="status">This parent is unavailable for Side Chat.</p>}
  </section>;
}
