import { useCallback, useLayoutEffect, useRef, useState, useSyncExternalStore } from "react";
import type { AttachmentCapabilities } from "../../api/types";
import {
  ATTACHMENT_RESTORE_NOTICE, addFiles, attachmentErrorForStorage, attachmentSaveFailed, hasPersistedAttachmentDraft, persistAttachments,
  restoreAttachments, subscribeAttachmentDraft, subscribeAttachmentSaveFailures, touchAttachmentDraft, trackAttachmentSave, useDroppedFiles, type DraftAttachment,
} from "./attachments";
import { bumpChatDraftRevision, getChatDraft } from "./drafts";

type Selection = { agentId: string; files: DraftAttachment[]; ready: boolean };

/** One agent's composer attachments (FS-03.R81–R86, TS-08.R189). Picker, paste,
 * drop, removal, restore and accepted-send cleanup all read and replace the same
 * ordered selection. Each composer keeps its own drag visuals, focus and send. */
export function useAttachmentDraft(agentId: string, limits?: AttachmentCapabilities) {
  const [selection, setSelection] = useState<Selection>(() => ({ agentId, files: [], ready: !hasPersistedAttachmentDraft(agentId) }));
  const [error, setError] = useState<string | null>(null);
  const saveFailed = useSyncExternalStore(subscribeAttachmentSaveFailures, () => attachmentSaveFailed(agentId));
  // Changes can follow each other before a render, so each one starts from the
  // selection the previous one published.
  const current = useRef(selection);
  const publish = useCallback((next: Selection) => {
    current.current = next;
    setSelection(next);
  }, []);

  useLayoutEffect(() => {
    let active = true;
    let changed = false;
    const ready = !hasPersistedAttachmentDraft(agentId);
    publish({ agentId, files: [], ready });
    setError(null);
    const unsubscribe = subscribeAttachmentDraft(agentId, (files) => {
      changed = true;
      publish({ ...current.current, files });
    });
    if (!ready) {
      void restoreAttachments(agentId).then((restored) => {
        // A change published during the read is newer than what it returned.
        if (active) publish({ agentId, files: changed ? current.current.files : restored, ready: true });
      }).catch(() => {
        if (active) setError("Saved attachments could not be restored. Reload before sending to avoid losing them.");
      });
    }
    return () => { active = false; unsubscribe(); };
  }, [agentId, publish]);

  // The first render for another agent still holds the previous one's files.
  const shown = selection.agentId === agentId ? selection : { files: [], ready: false };

  const save = (files: DraftAttachment[]) => {
    setError(null);
    const owner = current.current.agentId;
    // Publishes to this composer and any other one open on the same agent.
    const indexed = touchAttachmentDraft(owner, files, getChatDraft(owner) !== "");
    bumpChatDraftRevision(owner);
    trackAttachmentSave(owner, files, indexed, persistAttachments(owner, files));
  };

  const canAttach = () => {
    const { ready } = current.current;
    if (!ready) setError((previous) => previous ?? ATTACHMENT_RESTORE_NOTICE);
    return ready;
  };

  const admit = (files: FileList | File[], source: "picker" | "paste" | "drop") => {
    if (!canAttach()) return [];
    const before = current.current.files;
    const result = addFiles(before, files, source, limits);
    if (result.files.length !== before.length) save(result.files);
    return result.errors;
  };

  const dropped = useDroppedFiles(agentId, () => current.current.files.length, limits?.max_files, (file) => admit([file], "drop"));

  const storageError = saveFailed ? attachmentErrorForStorage() : null;

  return {
    files: shown.files,
    ready: shown.ready,
    error: error && storageError && error !== storageError ? `${error} ${storageError}` : error ?? storageError,
    setError,
    add: (files: FileList | File[], source: "picker" | "paste") => {
      if (!canAttach()) return;
      const errors = admit(files, source);
      dropped.clearErrors();
      setError(errors[0] ?? null);
    },
    remove: (id: string) => {
      const files = current.current.files.filter((file) => file.id !== id);
      if (files.length !== current.current.files.length) save(files);
    },
    drop: (transfer: DataTransfer) => { if (canAttach()) dropped.drop(transfer); },
    readingDrops: dropped.reading,
    dropErrors: dropped.errors,
    clearDropErrors: dropped.clearErrors,
  };
}
