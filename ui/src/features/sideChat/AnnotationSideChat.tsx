import * as Dialog from "@radix-ui/react-dialog";
import type { AnnotationDelivery } from "../../components/chat/annotationDelivery";
import { StartSideChat } from "./StartSideChat";

export function AnnotationSideChat({ delivery }: { delivery: AnnotationDelivery }) {
  const { source, recipientId, setRecipientId, sideChats, sending, connected, sideBatch, onSideCreated, closeSideBatch, launchedAgentId, resumeSideChat } = delivery;
  const recipient = sideChats.find((child) => child.agent_id === (launchedAgentId || recipientId));
  return <>
    <label className="side-chat-start">Side Chat recipient
      <select value={launchedAgentId || recipientId} disabled={sending || Boolean(launchedAgentId)} onChange={(event) => setRecipientId(event.target.value)}>
        <option value="">Choose a Side Chat</option>
        <option value="new">New Side Chat</option>
        {sideChats.map((child) => <option key={child.agent_id} value={child.agent_id}>{child.name}{child.running ? "" : " · Stopped"}</option>)}
        {launchedAgentId && !recipient && <option value={launchedAgentId}>{launchedAgentId}</option>}
        {!launchedAgentId && recipientId && recipientId !== "new" && !recipient && <option value={recipientId}>{recipientId} · Link unavailable</option>}
      </select>
    </label>
    {recipient && !recipient.running && <button type="button" className="ad-button-secondary" disabled={sending || !connected} onClick={() => void resumeSideChat(recipient.agent_id)}>Resume {recipient.name}</button>}
    <Dialog.Root open={Boolean(source && sideBatch)} onOpenChange={(open) => { if (!open) closeSideBatch(); }}>
      <Dialog.Portal>
        <Dialog.Overlay className="dialog-overlay" data-ui="dialog" data-slot="overlay" />
        <Dialog.Content className="dialog-content" data-ui="dialog" data-slot="content" data-variant="default" aria-describedby={undefined}>
          <Dialog.Title data-slot="title">Send annotations to a new Side Chat</Dialog.Title>
          {source && sideBatch && <StartSideChat parent={source} annotation={sideBatch} onCreated={onSideCreated} disabled={!connected} />}
          <Dialog.Close className="ad-button-secondary">Back to annotations</Dialog.Close>
        </Dialog.Content>
      </Dialog.Portal>
    </Dialog.Root>
  </>;
}
