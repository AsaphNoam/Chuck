import { useRef, useState } from "react";
import * as Dialog from "@radix-ui/react-dialog";
import { useQueryClient } from "@tanstack/react-query";
import { renameGroup } from "../../api/client";
import { QUERY_KEYS } from "../../api/config";
import { groupNameError } from "../ui/GroupPicker";

/** Relabels one project group's active members at once (FS-02.R87). A refusal
 *  changes nobody and keeps the dialog, its error and the typed name. */
export function RenameGroupDialog({ project, group, groups, onClose }: { project: string; group: string; groups: string[]; onClose: () => void }) {
  const [name, setName] = useState(group);
  const [error, setError] = useState("");
  const [pending, setPending] = useState(false);
  const inFlight = useRef(false);
  const queryClient = useQueryClient();
  const to = name.trim();
  const invalid = groupNameError(name);
  const merges = to !== group && groups.includes(to);
  const close = () => { if (!inFlight.current) onClose(); };
  const submit = async () => {
    if (inFlight.current || invalid || !to || to === group) return;
    inFlight.current = true;
    setPending(true);
    setError("");
    try {
      await renameGroup(project, group, to);
      // The rename also moved the label within the saved group order (FS-02.R94).
      void queryClient.invalidateQueries({ queryKey: QUERY_KEYS.projects });
      inFlight.current = false;
      onClose();
    } catch (err) {
      inFlight.current = false;
      setError(err instanceof Error ? err.message : String(err));
      setPending(false);
    }
  };
  return (
    <Dialog.Root open onOpenChange={(open) => { if (!open) close(); }}>
      <Dialog.Portal>
        <Dialog.Overlay className="dialog-overlay" data-ui="dialog" data-slot="overlay" />
        <Dialog.Content className="dialog-content rename-group-dialog" data-ui="dialog" data-slot="content" data-variant="default" aria-describedby={undefined}>
          <Dialog.Title data-slot="title">Rename group “<span className="dialog-label">{group}</span>”</Dialog.Title>
          <form className="config-form" onSubmit={(event) => { event.preventDefault(); void submit(); }}>
            <div className="form-field">
              <label htmlFor="rename-group">Name</label>
              <input id="rename-group" value={name} autoFocus onFocus={(event) => event.currentTarget.select()} onChange={(event) => setName(event.target.value)} disabled={pending} />
              {invalid
                ? <span className="form-error" role="alert">{invalid}</span>
                : merges && <span className="form-hint">“<span className="dialog-label">{to}</span>” already exists in this project. Renaming merges this group into it.</span>}
            </div>
            {error && <p className="form-error" role="alert">{error}</p>}
            <div className="form-actions" data-slot="actions">
              <button type="button" onClick={close} disabled={pending}>Cancel</button>
              <button type="submit" className="ad-button-primary" disabled={pending || !!invalid || !to || to === group}>{pending ? "Renaming…" : "Rename"}</button>
            </div>
          </form>
        </Dialog.Content>
      </Dialog.Portal>
    </Dialog.Root>
  );
}
