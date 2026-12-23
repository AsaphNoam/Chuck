import * as Dialog from "@radix-ui/react-dialog";
import * as Select from "@radix-ui/react-select";
import { AutoGrowTextarea } from "../../components/ui/AutoGrowTextarea";
import { ConfirmDialog } from "../../components/ui/ConfirmDialog";
import { ExpandIcon } from "../../components/ui/icons";
import { useId, useRef, useState } from "react";
import { newRequestId, useFollowUpMutations, useFollowUpPages, type FollowUp, type FollowUpError, type FollowUpSourceInput } from "../../api/followUps";
import type { AnnotationDraft } from "../../api/types";

// FS-23.R2: choosing Follow-ups on a selection opens this interactive menu.
// Create is focused, so Enter saves immediately; instructions are optional.
// The exact selection, a copied annotation instruction and the new input stay
// separate from the prose formulation writes later.

export type FollowUpCaptureRequest = {
  project: string;
  originAgentId: string;
  selection: string;
  /** The instruction of an existing annotation, copied without consuming it. */
  annotationInstruction?: string;
  /** A capture-side size refusal that keeps the exact material visible. */
  refusal?: string;
  source: FollowUpSourceInput;
};

export function followUpCaptureRefusal(excerpt: string) {
  // Match the server's followUpMaxSelection. Annotation excerpts use a separate limit.
  if (new TextEncoder().encode(excerpt).length > 60_000) {
    return "This passage exceeds the 60,000-byte follow-up capture limit. Select a shorter passage.";
  }
}

/** A pending annotation draft copied as a capture; the draft stays in the tray. */
export function draftFollowUpCapture(project: string, agentId: string, draft: AnnotationDraft, overall: string): FollowUpCaptureRequest {
  const excerpt = draft.excerpt;
  const instruction = [draft.instruction.trim(), overall.trim()].filter(Boolean).join("\n");
  const source: FollowUpSourceInput = draft.anchor_kind === "file"
    ? { kind: "file", label: "File annotation", excerpt, agent_id: agentId, path: draft.path, line_from: draft.start_line, line_to: draft.end_line }
    : { kind: "passage", label: "Transcript annotation", excerpt, agent_id: agentId, seq_from: draft.seq, seq_to: draft.seq,
      ...(draft.path ? { path: draft.path, line_from: draft.start_line, line_to: draft.end_line } : {}) };
  return { project, originAgentId: agentId, selection: excerpt, annotationInstruction: instruction || undefined, source, refusal: followUpCaptureRefusal(excerpt) };
}

export function FollowUpCaptureDialog({ request, onClose, onSaved }: {
  request: FollowUpCaptureRequest;
  onClose: () => void;
  onSaved?: () => void;
}) {
  const { create, update } = useFollowUpMutations(request.project);
  const targets = useFollowUpPages(request.project, undefined, "open");
  const open = (targets.data?.pages.flatMap((page) => page.items) ?? []).filter((item) => item.status === "open");
  const [instructions, setInstructions] = useState("");
  const [confirmDiscard, setConfirmDiscard] = useState(false);
  // null creates a new item; otherwise the source joins the chosen item at the
  // revision it was chosen from (FS-23.R4). The choice is kept even when the
  // item leaves the open list, so a resolved target is reported as a conflict
  // and never silently becomes a new follow-up (TS-16.R5/R6).
  const [target, setTarget] = useState<FollowUp | null>(null);
  const targetClosed = target !== null && target.status !== "open";
  const choices = target && !open.some((item) => item.item_id === target.item_id) ? [target, ...open] : open;
  const [error, setError] = useState("");
  // The same request id covers every retry of this capture (TS-16.R5/R6).
  const requestId = useRef(newRequestId());
  const addIds = useRef<Record<string, string>>({});
  const pending = create.isPending || update.isPending;
  const targetId = useId();
  const instructionsId = useId();
  const close = () => {
    if (pending) return;
    if (instructions.trim()) setConfirmDiscard(true);
    else onClose();
  };
  const submit = () => {
    if (pending || request.refusal || targetClosed) return;
    setError("");
    const existing = target;
    if (existing) {
      const id = (addIds.current[existing.item_id] ??= newRequestId());
      update.mutate({ itemId: existing.item_id, body: { request_id: id, expected_revision: existing.revision, add_sources: [request.source] } }, {
        onSuccess: () => { onSaved?.(); onClose(); },
        onError: (err) => {
          const current = (err as FollowUpError).details?.code === "revision_conflict" ? (err as FollowUpError).details?.current : undefined;
          if (current) {
            delete addIds.current[existing.item_id];
            // Retry against the version now shown; a closed item cannot take the source.
            setTarget(current);
            if (current.status !== "open") return;
          }
          setError(`${(err as Error).message} Your selection is kept; Add retries.`);
        },
      });
      return;
    }
    create.mutate({
      request_id: requestId.current,
      origin_agent_id: request.originAgentId,
      selection: request.selection,
      instruction: request.annotationInstruction,
      input: instructions.trim() || undefined,
      sources: [request.source],
    }, {
      onSuccess: () => { onSaved?.(); onClose(); },
      onError: (err) => setError(`${(err as Error).message} Your selection and note are kept; Create retries the same capture.`),
    });
  };
  return (
    <>
    <Dialog.Root open onOpenChange={(open) => { if (!open) close(); }}>
      <Dialog.Portal>
        <Dialog.Overlay className="dialog-overlay" data-ui="dialog" data-slot="overlay" />
        <Dialog.Content className="dialog-content follow-up-capture-dialog follow-up-modal" data-ui="dialog" data-slot="content" data-variant="default" aria-describedby={undefined}>
          <header className="follow-up-dialog-header">
            <div>
              <p className="follow-up-dialog-eyebrow">Follow-ups <span aria-hidden="true">·</span> <code>{request.source.label || request.source.kind}</code></p>
              <Dialog.Title data-slot="title">Park in Follow-ups</Dialog.Title>
            </div>
            <Dialog.Close className="ad-button-secondary">Close</Dialog.Close>
          </header>
          <form className="follow-up-modal-form" data-ui="follow-ups" data-slot="capture" onSubmit={(event) => { event.preventDefault(); submit(); }}>
            <div className="follow-up-modal-body">
            <div className="follow-up-capture-preview">
              <div className="follow-up-capture-preview-head"><span>Quoted selection</span><code>{request.source.label || request.source.kind}</code></div>
              <blockquote className={`follow-up-capture-selection${request.source.kind === "file" ? " follow-up-quote-mono" : ""}`}>{request.selection}</blockquote>
              {request.annotationInstruction && <p className="follow-up-capture-annotation">Annotation: {request.annotationInstruction}</p>}
            </div>
            <div className="follow-up-modal-field">
              <label htmlFor={targetId}>Add to</label>
              <Select.Root value={target?.item_id ?? "__new__"} onValueChange={(value) => { setError(""); setTarget(value === "__new__" ? null : choices.find((item) => item.item_id === value) ?? null); }}>
                <Select.Trigger id={targetId} className="follow-up-combobox-trigger">
                  <Select.Value />
                  <Select.Icon><ExpandIcon /></Select.Icon>
                </Select.Trigger>
                <Select.Portal>
                  <Select.Content position="popper" sideOffset={4} className="follow-up-combobox-menu">
                    <Select.Viewport>
                      <Select.Item value="__new__" className="follow-up-combobox-option">
                        <span aria-hidden="true">+</span>
                        <div><Select.ItemText>New follow-up</Select.ItemText><small>Create a fresh open follow-up from this selection</small></div>
                        <Select.ItemIndicator>✓</Select.ItemIndicator>
                      </Select.Item>
                      {choices.length > 0 && <Select.Group>
                        <Select.Label className="follow-up-combobox-divider">Existing open follow-ups</Select.Label>
                        {choices.map((item) => <Select.Item key={item.item_id} value={item.item_id} className="follow-up-combobox-option">
                          <div><Select.ItemText>{item.title || item.capture_selection?.slice(0, 60) || "Untitled follow-up"}</Select.ItemText><small>{item.origin_name || "Project"} · {item.source_count ?? item.sources?.length ?? 0} {(item.source_count ?? item.sources?.length) === 1 ? "source" : "sources"}</small></div>
                          <Select.ItemIndicator>✓</Select.ItemIndicator>
                        </Select.Item>)}
                      </Select.Group>}
                    </Select.Viewport>
                    {targets.hasNextPage && <div className="follow-up-combobox-footer"><button type="button" className="ad-button-secondary" disabled={targets.isFetchingNextPage} onClick={() => void targets.fetchNextPage()}>
                      {targets.isFetchingNextPage ? "Loading…" : "Load more follow-ups"}
                    </button></div>}
                  </Select.Content>
                </Select.Portal>
              </Select.Root>
            </div>
            {targets.isFetchNextPageError && <p role="alert">Could not load more follow-ups. Try again.</p>}
            {!target && <div className="follow-up-modal-field"><label htmlFor={instructionsId}>Instructions <span className="follow-up-optional">(optional)</span></label>
              <AutoGrowTextarea id={instructionsId} rows={3} value={instructions} onChange={(event) => setInstructions(event.target.value)}
                placeholder="Why park this? What should be decided later?"
                onKeyDown={(event) => { if (event.key === "Enter" && (event.metaKey || event.ctrlKey)) { event.preventDefault(); submit(); } }} />
            </div>}
            {targetClosed && <div className="follow-up-modal-callout" role="alert"><strong>Follow-up no longer open</strong>
              <p>“{target.title || "Untitled follow-up"}” was resolved elsewhere. Your selection is kept; choose another follow-up or New follow-up.</p></div>}
            {request.refusal && <div className="follow-up-modal-callout follow-up-modal-refusal" role="alert"><strong>Capture refused</strong><p>{request.refusal}</p></div>}
            {error && <div className="follow-up-modal-callout" role="alert"><strong>Could not save capture</strong><p>{error}</p></div>}
            </div>
            <footer className="follow-up-modal-footer follow-up-actions">
              <button type="button" className="ad-button-secondary" onClick={close}>Cancel</button>
              <button type="submit" className="ad-button-primary" autoFocus disabled={pending || Boolean(request.refusal) || targetClosed}>{target ? "Add source" : "Create follow-up"}</button>
            </footer>
          </form>
        </Dialog.Content>
      </Dialog.Portal>
    </Dialog.Root>
    <ConfirmDialog open={confirmDiscard} title="Discard follow-up instructions?" confirmLabel="Discard instructions"
      destructive onCancel={() => setConfirmDiscard(false)} onConfirm={onClose}>
      The instructions you entered will be lost.
    </ConfirmDialog>
    </>
  );
}
