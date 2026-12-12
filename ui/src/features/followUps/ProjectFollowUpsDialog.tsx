import * as Dialog from "@radix-ui/react-dialog";
import { useMemo, type RefObject } from "react";
import { useNavigate } from "react-router-dom";
import { useAgentStore } from "../../store/agentStore";
import { collectionScope } from "../../api/followUps";
import { FuIcon } from "./FollowUpIcon";
import { FollowUpsPanel, sourceConversationPath } from "./FollowUpsPanel";

// FS-23.R1/R2: the project's existing Follow-ups, grouped by originating chat
// (including stopped and archived origins) plus project-wide items. New items
// are attributed to a running chat or the entire project. With a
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
    .filter((agent) => !collectionId && agent.project === projectId && agent.interface === "chat" && agent.running && !agent.archived)
    .sort((a, b) => a.name.localeCompare(b.name))
    .map((agent) => ({ agent_id: agent.agent_id, name: agent.name })), [agents, projectId, collectionId]);
  return (
    <Dialog.Root open onOpenChange={(open) => { if (!open) onClose(); }}>
      <Dialog.Portal>
        <Dialog.Overlay className="dialog-overlay follow-ups-overlay" data-ui="dialog" data-slot="overlay" />
        <Dialog.Content className="dialog-content project-follow-ups follow-up-modal" data-ui="dialog" data-slot="content" data-variant="default"
          aria-describedby={undefined}
          onCloseAutoFocus={(event) => { event.preventDefault(); returnFocus?.current?.focus(); }}>
          <header className="follow-up-dialog-header">
            <div>
              <div className="follow-ups-project-eyebrow"><FuIcon name="bookmark" size={13} />Project follow-ups</div>
              <Dialog.Title data-slot="title">Follow-ups · {title}</Dialog.Title>
            </div>
            <Dialog.Close asChild><button type="button" className="ad-button-secondary">Close</button></Dialog.Close>
          </header>
          <FollowUpsPanel project={collectionId ? collectionScope(collectionId) : projectId} origins={origins} variant="project"
            onOpenSource={(item, source) => { onClose(); navigate(sourceConversationPath(item, source)); }} />
          <footer className="follow-up-modal-footer follow-up-project-footer">Includes active, stopped, and archived chats</footer>
        </Dialog.Content>
      </Dialog.Portal>
    </Dialog.Root>
  );
}
