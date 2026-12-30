import type { AgentState } from "../../api/types";

export function ArchiveLinkedChats({ children, onOpen }: {
  children: AgentState[];
  onOpen?: (id: string) => void;
}) {
  return <>
    <p>Archive or promote each active Side Chat before archiving the parent. Archiving retains its conversation.</p>
    <ul>{children.map((child) => <li key={child.agent_id}>
      <a href={`/agent/${encodeURIComponent(child.agent_id)}`} onClick={onOpen ? (event) => {
        event.preventDefault();
        onOpen(child.agent_id);
      } : undefined}>{child.name}</a>
    </li>)}</ul>
  </>;
}
