import { ConfirmDialog } from "../components/ui";
import { hostNoun } from "../lib/host";
import type { AgentState } from "../api/types";
import { ArchiveLinkedChats } from "../features/sideChat/ArchiveLinkedChats";

export function StopAgentDialog({ open, busy, offline, error, onCancel, onStop, onArchive, archiveBlocked = [], onOpenChild }: {
  open: boolean;
  busy: boolean;
  offline: boolean;
  error: string | null;
  onCancel: () => void;
  onStop: () => void;
  onArchive: () => void;
  archiveBlocked?: AgentState[];
  onOpenChild?: (id: string) => void;
}) {
  return (
    <ConfirmDialog
      open={open}
      title="Stop this agent?"
      confirmLabel="Stop"
      alternateConfirm={archiveBlocked.length ? undefined : { label: "Stop and archive", onConfirm: onArchive }}
      destructive
      pending={busy}
      confirmDisabled={offline}
      confirmDisabledReason={`Reconnect to the ${hostNoun()} to stop this agent.`}
      onCancel={() => { if (!busy) onCancel(); }}
      onConfirm={onStop}
    >
      <p>Stop keeps the session available to resume. {!archiveBlocked.length && "Stop and archive removes it from phone lists. You can restore it on the desktop."}</p>
      {archiveBlocked.length > 0 && <ArchiveLinkedChats children={archiveBlocked} onOpen={onOpenChild} />}
      {error && <p className="phone-error" role="alert">{error}</p>}
    </ConfirmDialog>
  );
}
