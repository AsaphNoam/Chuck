import { encodePrompt, getDraftAdmission, settleDraftHandoff, type ChatQueueEntry, type DraftAdmission, type WithdrawnPrompt } from "../../api/client";
import type { AttachmentDescriptor } from "../../api/types";
import { deleteChatDraftRecord, newRequestId, readChatDraftRecord, removeAcceptedAttachments, updateChatDraftRecord, type DraftAttachment } from "./attachments";
import { noteDraftChange } from "./draftIndex";

type Origin = { token: string; offset: number };
type Piece = { text: string; origin?: Origin };
type Range = { from: number; to: number };
type Transfer = { token: string; text: string; expires: number; revision: number; available: Range[]; restored?: Range[] };
type Slot = { token: string; requestId: string; expires: number; text: string; draftId: string };
export type DraftMark = { draftId: string; revision: number };
export type TrackedSend = { requestId: string; draftId: string; revision: number; pieces: Piece[]; files: DraftAttachment[] };
export type QueueEditDraft = {
  entry: ChatQueueEntry;
  text: string;
  retained: AttachmentDescriptor[];
  files: DraftAttachment[];
  requestId: string;
};
type Draft = {
  id: string;
  revision: number;
  pieces: Piece[];
  transfers: Transfer[];
  slots: Slot[];
  sends: TrackedSend[];
  queueEdit?: QueueEditDraft;
};
type Current = {
  draft?: Draft;
  pieces: Piece[];
  edits: number;
  savedEdits: number;
  pendingQueueEdit?: QueueEditDraft;
  queueEditSave?: Promise<void>;
  saving?: boolean;
  queue: Promise<unknown>;
  publish: (text: string) => void;
  error: (error: unknown) => void;
};
const currentDrafts = new Map<string, Current>();
const sendListeners = new Map<string, Set<(sends: TrackedSend[]) => void>>();
const textOf = (pieces: Piece[]) => pieces.map(piece => piece.text).join("");
const plain = (text: string): Piece[] => text ? [{ text }] : [];

export function trackedSendText(send: TrackedSend) { return textOf(send.pieces); }

export function subscribeTrackedSends(agentId: string, listener: (sends: TrackedSend[]) => void) {
  const set = sendListeners.get(agentId) ?? new Set();
  sendListeners.set(agentId, set);
  set.add(listener);
  listener(currentDrafts.get(agentId)?.draft?.sends ?? []);
  return () => { set.delete(listener); if (!set.size) sendListeners.delete(agentId); };
}

function publishSends(agentId: string, record: Draft) {
  sendListeners.get(agentId)?.forEach(listener => listener(record.sends));
}

function slice(pieces: Piece[], start: number, end: number): Piece[] {
  const result: Piece[] = [];
  let offset = 0;
  for (const piece of pieces) {
    const from = Math.max(0, start - offset);
    const to = Math.min(piece.text.length, end - offset);
    if (from < to) result.push({ text: piece.text.slice(from, to), origin: piece.origin && { ...piece.origin, offset: piece.origin.offset + from } });
    offset += piece.text.length;
  }
  return result;
}

// Prefer the browser's edit span when it verifies against the old and new
// values. This distinguishes newly inserted text from identical old text.
function editPieces(pieces: Piece[], text: string, span?: { from: number; to: number }) {
  const old = textOf(pieces);
  let from = span?.from ?? 0;
  let suffix = span ? old.length - span.to : 0;
  if (!span || from + suffix > text.length || old.slice(0, from) !== text.slice(0, from) ||
      old.slice(old.length - suffix) !== text.slice(text.length - suffix)) {
    from = 0;
    while (from < old.length && from < text.length && old[from] === text[from]) from++;
    suffix = 0;
    while (suffix < old.length - from && suffix < text.length - from &&
      old[old.length - suffix - 1] === text[text.length - suffix - 1]) suffix++;
  }
  const changes = [
    ...slice(pieces, 0, from), ...plain(text.slice(from, text.length - suffix)), ...slice(pieces, old.length - suffix, old.length),
  ];
  const merged: Piece[] = [];
  for (const piece of changes) {
    const last = merged[merged.length - 1];
    const sameOrigin = last?.origin && piece.origin
      && last.origin.token === piece.origin.token && last.origin.offset + last.text.length === piece.origin.offset;
    if (last && (sameOrigin || !last.origin && !piece.origin)) last.text += piece.text;
    else merged.push(piece);
  }
  return merged;
}

function ranges(pieces: Piece[], token: string): Range[] {
  return pieces.flatMap(({ text, origin }) => origin?.token === token ? [{ from: origin.offset, to: origin.offset + text.length }] : []);
}

function subtract(available: Range[], removed: Range[]) {
  return removed.reduce((remaining, cut) => remaining.flatMap((range) => {
    if (cut.to <= range.from || cut.from >= range.to) return [range];
    return [
      ...(range.from < cut.from ? [{ from: range.from, to: cut.from }] : []),
      ...(cut.to < range.to ? [{ from: cut.to, to: range.to }] : []),
    ];
  }), available);
}

function available(record: Draft, transfer: Transfer) {
  return subtract(transfer.available, record.sends.flatMap(send => ranges(send.pieces, transfer.token)));
}

function eligible(record: Draft, pieces: Piece[]): Piece[] {
  return pieces.flatMap(piece => {
    const origin = piece.origin;
    if (!origin) return [piece];
    const transfer = record.transfers.find(item => item.token === origin.token);
    if (!transfer) return [];
    return available(record, transfer).flatMap(range => {
      const from = Math.max(0, range.from - origin.offset);
      const to = Math.min(piece.text.length, range.to - origin.offset);
      return from < to ? [{ text: piece.text.slice(from, to), origin: { ...origin, offset: origin.offset + from } }] : [];
    });
  });
}

function merge(record: Draft, live: Piece[], revision: number) {
  const additions = record.transfers.filter(item => item.revision > revision).slice().reverse();
  const pieces = eligible(record, live);
  const unseen = additions.map(transfer =>
    eligible(record, subtract(transfer.restored ?? transfer.available, ranges(pieces, transfer.token)).map(({ from, to }) => ({
      text: transfer.text.slice(from, to), origin: { token: transfer.token, offset: from },
    }))));
  const blocks = [...unseen, pieces].filter(block => block.length);
  return blocks.flatMap((block, index) => index < blocks.length - 1 && !textOf(block).endsWith("\n\n")
    ? [...block, ...plain("\n\n")] : block);
}

async function readDecisions(agentId: string, record: Draft | undefined, confirmed?: ReadonlyMap<string, DraftAdmission>) {
  const decisions = new Map(confirmed);
  await Promise.all(record?.sends.map(async send => {
    if (decisions.has(send.requestId)) return;
    try { decisions.set(send.requestId, await getDraftAdmission(agentId, send.requestId)); }
    catch { /* A failed read still fences the reserved ranges. */ }
  }) ?? []);
  return decisions;
}

function reconcile(record: Draft, decisions: Map<string, DraftAdmission>, acceptedFiles: Set<string>) {
  for (const send of record.sends.slice()) {
    const decision = decisions.get(send.requestId);
    if (decision !== "accepted" && decision !== "refused") continue;
    const sameDraft = send.draftId === record.id;
    if (decision === "accepted") {
      send.files.forEach(file => acceptedFiles.add(file.id));
      record.transfers = record.transfers.map(transfer => ({ ...transfer, available: subtract(transfer.available, ranges(send.pieces, transfer.token)) }));
      record.pieces = sameDraft && send.revision === record.revision ? [] : record.pieces;
    } else if (sameDraft) {
      if (send.revision === record.revision) record.pieces = send.pieces;
      record.transfers = record.transfers.map(transfer => {
        const restored = ranges(send.pieces, transfer.token);
        return restored.length ? { ...transfer, restored, revision: record.revision + 1 } : transfer;
      });
    } else {
      record.transfers = record.transfers.map(transfer => ({ ...transfer, available: subtract(transfer.available, ranges(send.pieces, transfer.token)) }));
    }
    record.sends = record.sends.filter(item => item.requestId !== send.requestId);
    record.pieces = merge(record, record.pieces, record.revision);
    record.revision++;
  }
}

function enqueue<T>(current: Current, task: () => Promise<T>) {
  const pending = current.queue.then(task, task);
  current.queue = pending.catch(() => undefined);
  return pending;
}

function autosave(agentId: string, current: Current) {
  if (current.saving) return;
  current.saving = true;
  void enqueue(current, () => mutate(agentId, current, record => { record.revision++; }))
    .then(() => {
      current.saving = false;
      if (current.savedEdits !== current.edits) autosave(agentId, current);
    }, reason => {
      current.saving = false;
      if (currentDrafts.get(agentId) === current) current.error(reason);
    });
}

async function mutate<T>(agentId: string, current: Current, change: (record: Draft) => T, confirmed?: ReadonlyMap<string, DraftAdmission>) {
  const decisions = await readDecisions(agentId, await readChatDraftRecord<Draft>(agentId), confirmed);
  let edit: number;
  let result: T;
  const acceptedFiles = new Set<string>();
  const next = await updateChatDraftRecord<Draft>(agentId, prior => {
    if (currentDrafts.get(agentId) !== current) throw new Error("The conversation was removed.");
    const record = prior ?? { id: newRequestId(), revision: 0, pieces: current.pieces, transfers: [], slots: [], sends: [] };
    const baseline = current.draft;
    edit = current.edits;
    reconcile(record, decisions, acceptedFiles);
    if (edit !== current.savedEdits && (!baseline || baseline.id === record.id)) {
      if (!baseline && prior) {
        // Another tab already migrated this draft. Only a local edit can
        // replace its text; the old localStorage value is an import source.
        record.pieces = merge(record, current.pieces, 0);
      } else {
        record.pieces = merge(record, current.pieces, baseline?.revision ?? 0);
      }
    }
    result = change(record);
    record.pieces = eligible(record, record.pieces);
    // Exhausted tokens only need a tombstone until the DELETE reply expires.
    record.transfers = record.transfers.filter(transfer => transfer.available.length || transfer.expires > Date.now());
    return record;
  });
  if (currentDrafts.get(agentId) !== current) return result!;
  publishSends(agentId, next);
  if (edit! === current.edits) {
    const before = textOf(current.pieces);
    current.draft = next;
    current.savedEdits = edit!;
    current.pieces = next.pieces;
    if (textOf(next.pieces) !== before) current.publish(textOf(next.pieces));
  }
  if (acceptedFiles.size) await removeAcceptedAttachments(agentId, [...acceptedFiles], next.pieces.length > 0).catch(current.error);
  return result!;
}

export function currentQueuedDraft(agentId: string) { return currentDrafts.has(agentId); }

export async function readQueueEdit(agentId: string) {
  const read = async () => (await readChatDraftRecord<Draft>(agentId))?.queueEdit;
  const current = currentDrafts.get(agentId);
  return current ? enqueue(current, read) : read();
}

export function saveQueueEdit(agentId: string, edit: QueueEditDraft) {
  const current = currentDrafts.get(agentId);
  if (!current) return Promise.reject(new Error("The conversation's draft storage is unavailable."));
  current.pendingQueueEdit = edit;
  current.queueEditSave ??= enqueue(current, async () => {
    try {
      while (current.pendingQueueEdit && currentDrafts.get(agentId) === current) {
        const next = current.pendingQueueEdit;
        current.pendingQueueEdit = undefined;
        noteDraftChange(agentId, { queueEdit: true }, false);
        await updateChatDraftRecord<Draft>(agentId, prior => ({
          ...(prior ?? { id: newRequestId(), revision: 0, pieces: current.pieces, transfers: [], slots: [], sends: [] }),
          queueEdit: next,
        }));
      }
    } finally {
      current.queueEditSave = undefined;
    }
  });
  return current.queueEditSave;
}

export async function clearQueueEdit(agentId: string, requestId: string) {
  const current = currentDrafts.get(agentId);
  if (!current) return;
  await enqueue(current, async () => {
    if (currentDrafts.get(agentId) !== current) return;
    const record = await updateChatDraftRecord<Draft | undefined>(agentId, prior => {
      if (prior?.queueEdit?.requestId === requestId) delete prior.queueEdit;
      return prior;
    });
    if (!record?.queueEdit) noteDraftChange(agentId, { queueEdit: false }, false);
  });
}

export function openQueuedDraft(agentId: string, legacyText: string, publish: Current["publish"], error: Current["error"]) {
  let current = currentDrafts.get(agentId);
  if (!current) {
    current = { pieces: plain(legacyText), edits: 0, savedEdits: 0, queue: Promise.resolve(), publish, error };
    currentDrafts.set(agentId, current);
  }
  current.publish = publish;
  current.error = error;
  void syncQueuedDraft(agentId).catch(error);
}

export function updateQueuedText(agentId: string, text: string, span?: { from: number; to: number }) {
  const current = currentDrafts.get(agentId);
  if (!current) return false;
  current.pieces = editPieces(current.pieces, text, span);
  current.edits++;
  autosave(agentId, current);
  return true;
}

export function resetQueuedText(agentId: string) {
  const current = currentDrafts.get(agentId);
  if (!current) return;
  current.pieces = [];
  current.edits++;
  current.publish("");
  void enqueue(current, () => mutate(agentId, current, record => {
    record.id = newRequestId();
    record.revision++;
    record.pieces = [];
    record.transfers = record.transfers.map(transfer => ({ ...transfer, available: [] }));
  })).catch(current.error);
}

// Clears submitted text only while the durable record still holds exactly what
// was sent: the same text, draft and revision. Another
// tab's later save or withdrawal changes the revision, so it survives.
export function clearSentQueuedText(agentId: string, text: string, mark: DraftMark) {
  const current = currentDrafts.get(agentId);
  const edit = current?.edits;
  const clear = (record: Draft) => {
    if (edit !== current?.edits || current?.edits !== current?.savedEdits || textOf(record.pieces) !== text) return false;
    if (record.id !== mark.draftId || record.revision !== mark.revision) return false;
    record.revision++;
    record.pieces = [];
    return true;
  };
  if (current) return enqueue(current, () => mutate(agentId, current, clear));
  let cleared = false;
  return updateChatDraftRecord<Draft | undefined>(agentId, record => {
    if (record) cleared = clear(record);
    return record;
  }).then(() => cleared);
}

// Captures the shared draft identity a Send submits, after this tab's pending
// saves, when the durable text is exactly the submitted text.
export function markQueuedDraft(agentId: string, text: string): Promise<DraftMark | undefined> {
  const current = currentDrafts.get(agentId);
  if (!current) return Promise.resolve(undefined);
  return enqueue(current, () => mutate(agentId, current, record => {
    const baseline = current.draft;
    if (baseline?.id === record.id && baseline.revision === record.revision && textOf(record.pieces) === text) {
      return { draftId: record.id, revision: record.revision };
    }
  }));
}

export function deleteQueuedDraft(agentId: string) {
  const current = currentDrafts.get(agentId);
  currentDrafts.delete(agentId);
  if (current) return enqueue(current, () => deleteChatDraftRecord(agentId));
  return deleteChatDraftRecord(agentId);
}

// Retention eviction removes the durable text even when this tab never opened
// the draft. Unresolved Send snapshots and unapplied withdrawal slots stay so
// their outcomes still settle once (FS-03.R36, TS-08.R186).
export function evictQueuedText(agentId: string) {
  const current = currentDrafts.get(agentId);
  const clear = (record: Draft) => {
    record.revision++;
    record.pieces = [];
    delete record.queueEdit;
    record.transfers = record.transfers.map(transfer => ({ ...transfer, available: [] }));
  };
  if (current) {
    current.pieces = [];
    current.edits++;
    current.publish("");
    void enqueue(current, () => mutate(agentId, current, clear)).catch(current.error);
    return;
  }
  void updateChatDraftRecord<Draft | undefined>(agentId, prior => {
    if (prior) clear(prior);
    return prior;
  }).catch(() => undefined);
}

export async function syncQueuedDraft(agentId: string) {
  const current = currentDrafts.get(agentId);
  if (!current) return;
  const slots = await enqueue(current, () => mutate(agentId, current, record => record.slots));
  for (const slot of slots) await acknowledgeSlot(agentId, current, slot);
}

export function storeWithdrawnDraft(agentId: string, reply: WithdrawnPrompt) {
  const current = currentDrafts.get(agentId);
  const { handoff_token: token, handoff_expires_at: deadline, message } = reply;
  if (!token || !deadline || !message?.request_id) return Promise.resolve();
  const requestId = message.request_id;
  const expires = Date.parse(deadline);
  return (async () => {
    let slot: Slot | undefined;
    try {
      if (!current) throw new Error("The draft could not be opened.");
      slot = await enqueue(current, () => mutate(agentId, current, record => {
        if (expires <= Date.now() || record.transfers.some(applied => applied.token === token)) return;
        const existing = record.slots.find(item => item.token === token);
        if (existing) return existing;
        const staged = { token, requestId, expires, text: message.text, draftId: record.id };
        record.slots.push(staged);
        return staged;
      }));
    } catch (error) {
      await settleDraftHandoff(agentId, requestId, token, true).catch(() => undefined);
      throw error;
    }
    if (current && slot) await acknowledgeSlot(agentId, current, slot);
  })();
}

async function acknowledgeSlot(agentId: string, current: Current, slot: Slot) {
  try {
    await settleDraftHandoff(agentId, slot.requestId, slot.token);
  } catch (error) {
    if ((error as { code?: string })?.code !== "handoff_expired") throw error;
    await enqueue(current, () => mutate(agentId, current, record => {
      record.slots = record.slots.filter(item => item.token !== slot.token);
    }));
    throw new Error("The draft transfer expired. The message is available in recovery.");
  }
  await enqueue(current, () => mutate(agentId, current, record => {
    if (!record.slots.some(item => item.token === slot.token)) return;
    const text = record.pieces.length ? slot.text + "\n\n" : slot.text;
    record.revision++;
    record.transfers.push({ token: slot.token, text, expires: slot.expires, revision: record.revision, available: [{ from: 0, to: text.length }] });
    record.pieces = [{ text, origin: { token: slot.token, offset: 0 } }, ...record.pieces];
    record.slots = record.slots.filter(item => item.token !== slot.token);
  }));
}

export function reserveQueuedSend(agentId: string, text: string, files: DraftAttachment[], requestId: string, ordinaryID: string) {
  const current = currentDrafts.get(agentId);
  if (!current) return;
  const submittedView = textOf(current.pieces);
  if (text !== submittedView) return Promise.reject(new Error("The draft changed. Review the composer before sending."));
  const submittedEdit = current.edits;
  return enqueue(current, () => mutate(agentId, current, record => {
    if (submittedEdit !== current.edits) throw new Error("The draft changed. Review the composer before sending.");
    const baseline = current.draft;
    // With no unsaved edit, this tab's view is its last baseline. If another
    // tab saved, cleared or evicted the record since, the view is stale: show
    // the durable draft instead of writing the old view back (FS-03.R36).
    if (current.edits === current.savedEdits && baseline && (baseline.id !== record.id || baseline.revision !== record.revision)) {
      return { request: undefined, send: undefined };
    }
    const pieces = baseline?.id === record.id ? merge(record, current.pieces, baseline.revision) : record.pieces;
    if (textOf(pieces) !== submittedView) {
      // A server decision or another tab changed the sendable draft while
      // this composer held an older view. Publish the merge before sending.
      record.pieces = pieces;
      return { request: undefined, send: undefined };
    }
    record.pieces = pieces;
    const tracked = pieces.some(piece => piece.origin);
    const outbound = textOf(pieces);
    const request = encodePrompt(outbound, files, tracked ? requestId : ordinaryID, tracked);
    if (!outbound.trim() && files.length === 0) throw new Error("Check the previous Send before sending this message.");
    if (tracked) {
      if (record.sends.length >= 20) throw new Error("Check previous Sends before sending more withdrawn text.");
      const send = { requestId, draftId: record.id, revision: record.revision, pieces, files };
      record.sends.push(send);
      return { request, send };
    }
    return { request, send: undefined, text: outbound, mark: { draftId: record.id, revision: record.revision } };
  }));
}

export async function refreshTrackedSends(agentId: string, confirmed?: ReadonlyMap<string, DraftAdmission>) {
  const current = currentDrafts.get(agentId);
  if (current) await enqueue(current, () => mutate(agentId, current, () => undefined, confirmed));
}
