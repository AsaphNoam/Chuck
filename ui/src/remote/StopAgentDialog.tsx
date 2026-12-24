import { ConfirmDialog } from "../components/ui";
import { hostNoun } from "../lib/host";

export function StopAgentDialog({ open, busy, offline, error, onCancel, onStop, onArchive }: {
  open: boolean;
  busy: boolean;
  offline: boolean;
  error: string | null;
  onCancel: () => void;
  onStop: () => void;
  onArchive: () => void;
}) {
  return (
    <ConfirmDialog
      open={open}
      title="Stop this agent?"
      confirmLabel="Stop"
      alternateConfirm={{ label: "Stop and archive", onConfirm: onArchive }}
      destructive
      pending={busy}
      confirmDisabled={offline}
      confirmDisabledReason={`Reconnect to the ${hostNoun()} to stop this agent.`}
      onCancel={() => { if (!busy) onCancel(); }}
      onConfirm={onStop}
    >
      <p>Stop keeps the session available to resume. Stop and archive removes it from phone lists. You can restore it on the desktop.</p>
      {error && <p className="phone-error" role="alert">{error}</p>}
    </ConfirmDialog>
  );
}
