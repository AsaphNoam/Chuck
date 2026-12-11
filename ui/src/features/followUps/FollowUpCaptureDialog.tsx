import * as Dialog from "@radix-ui/react-dialog";
import { AutoGrowTextarea } from "../../components/ui/AutoGrowTextarea";
import { useRef, useState } from "react";
import { newRequestId, useFollowUpMutations, useFollowUpPages, type FollowUpError, type FollowUpSourceInput } from "../../api/followUps";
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
  // "" creates a new item; otherwise the source joins that existing item (FS-23.R4).
  const [target, setTarget] = useState("");
  const [error, setError] = useState("");
  // The same request id covers every retry of this capture (TS-16.R5/R6).
  const requestId = useRef(newRequestId());
  const addIds = useRef<Record<string, string>>({});
  const pending = create.isPending || update.isPending;
  const submit = () => {
    if (pending || request.refusal) return;
    setError("");
    const existing = open.find((item) => item.item_id === target);
    if (existing) {
      const id = (addIds.current[existing.item_id] ??= newRequestId());
      update.mutate({ itemId: existing.item_id, body: { request_id: id, expected_revision: existing.revision, add_sources: [request.source] } }, {
        onSuccess: () => { onSaved?.(); onClose(); },
        onError: (err) => {
          if ((err as FollowUpError).details?.code === "revision_conflict") delete addIds.current[existing.item_id];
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
    <Dialog.Root open onOpenChange={(open) => { if (!open) onClose(); }}>
      <Dialog.Portal>
        <Dialog.Overlay className="dialog-overlay" data-ui="dialog" data-slot="overlay" />
        <Dialog.Content className="dialog-content follow-up-capture-dialog" data-ui="dialog" data-slot="content" data-variant="default" aria-describedby={undefined}>
          <Dialog.Title data-slot="title">Follow-up</Dialog.Title>
          <form className="follow-up-new" data-ui="follow-ups" data-slot="capture" onSubmit={(event) => { event.preventDefault(); submit(); }}>
            <blockquote className="follow-up-capture-selection">{request.selection}</blockquote>
            {request.refusal && <p className="follow-up-error" role="alert">{request.refusal}</p>}
            {request.annotationInstruction && <p className="follow-up-capture-annotation">Annotation: {request.annotationInstruction}</p>}
            {open.length > 0 && (
              <label>Add to
                <select value={target} onChange={(event) => setTarget(event.target.value)}>
                  <option value="">New follow-up</option>
                  {open.map((item) => <option key={item.item_id} value={item.item_id}>{item.title || item.capture_selection?.slice(0, 60) || "Untitled follow-up"} · {item.origin_name}</option>)}
                </select>
              </label>
            )}
            {targets.hasNextPage && <button type="button" className="ad-button-secondary" disabled={targets.isFetchingNextPage} onClick={() => void targets.fetchNextPage()}>
              {targets.isFetchingNextPage ? "Loading…" : "Load more follow-ups"}
            </button>}
            {targets.isFetchNextPageError && <p role="alert">Could not load more follow-ups. Try again.</p>}
            {!target && <label>Instructions (optional)
              <AutoGrowTextarea rows={3} value={instructions} onChange={(event) => setInstructions(event.target.value)}
                placeholder="Why park this? What should be decided later?"
                onKeyDown={(event) => { if (event.key === "Enter" && (event.metaKey || event.ctrlKey)) { event.preventDefault(); submit(); } }} />
            </label>}
            {error && <p className="follow-up-error" role="alert">{error}</p>}
            <div className="follow-up-actions">
              <button type="button" className="ad-button-secondary" onClick={onClose}>Cancel</button>
              <button type="submit" className="ad-button-primary" autoFocus disabled={pending || Boolean(request.refusal)}>{target ? "Add source" : "Create follow-up"}</button>
            </div>
          </form>
        </Dialog.Content>
      </Dialog.Portal>
    </Dialog.Root>
  );
}
