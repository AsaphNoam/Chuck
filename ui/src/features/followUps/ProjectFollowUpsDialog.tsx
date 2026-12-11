import * as Dialog from "@radix-ui/react-dialog";
import { useMemo, type RefObject } from "react";
import { useNavigate } from "react-router-dom";
import { useAgentStore } from "../../store/agentStore";
import { collectionScope } from "../../api/followUps";
import { FollowUpsPanel, sourceConversationPath } from "./FollowUpsPanel";

// FS-23.R1: the project's Follow-ups, grouped by originating chat, including
// stopped and archived origins known only from their items. With a
// collectionId it opens a retained collection whose project definition was
// removed or replaced (FS-23.R6, TS-16.R4); origins then come from its items.
export function ProjectFollowUpsDialog({ projectId, title, collectionId, onClose, returnFocus }: {
  projectId: string;
  title: string;
  collectionId?: string;
  onClose: () => void;
  returnFocus?: RefObject<HTMLButtonElement | null>;
}) {
  const agents = useAgentStore((state) => state.agents);
  const navigate = useNavigate();
  const origins = useMemo(() => Object.values(agents)
    .filter((agent) => !collectionId && agent.project === projectId && agent.interface === "chat")
    .sort((a, b) => a.name.localeCompare(b.name))
    .map((agent) => ({ agent_id: agent.agent_id, name: agent.name })), [agents, projectId, collectionId]);
  return (
    <Dialog.Root open onOpenChange={(open) => { if (!open) onClose(); }}>
      <Dialog.Portal>
        <Dialog.Overlay className="dialog-overlay" data-ui="dialog" data-slot="overlay" />
        <Dialog.Content className="dialog-content project-follow-ups" data-ui="dialog" data-slot="content" data-variant="default"
          aria-describedby={undefined}
          onCloseAutoFocus={(event) => { event.preventDefault(); returnFocus?.current?.focus(); }}>
          <header className="project-files-header">
            <Dialog.Title data-slot="title">Follow-ups · {title}</Dialog.Title>
            <Dialog.Close asChild><button type="button" className="ad-button-secondary">Close</button></Dialog.Close>
          </header>
          <FollowUpsPanel project={collectionId ? collectionScope(collectionId) : projectId} origins={origins} variant="project"
            onOpenSource={(item, source) => { onClose(); navigate(sourceConversationPath(item, source)); }} />
        </Dialog.Content>
      </Dialog.Portal>
    </Dialog.Root>
  );
}
