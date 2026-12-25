const indexKey = "chuck-chat-draft-index";
const textDraftKey = "chuck-chat-drafts";
const attachmentDB = "chuck-chat-attachments";
const attachmentStore = "drafts";

export type DraftIndexEntry = { editedAt: number; text: boolean; attachments: boolean; pending?: boolean; queueEdit?: boolean; requestId: string };
export type DraftIndex = Record<string, DraftIndexEntry>;
// `evicted` is true when the 20-draft retention bound dropped the drafts, and
// false when the caller itself reported that the agent no longer has one.
const evictionListeners = new Set<(agentIds: string[], evicted: boolean) => void>();

export function registerDraftEvictionListener(listener: (agentIds: string[], evicted: boolean) => void) {
  evictionListeners.add(listener);
  return () => { evictionListeners.delete(listener); };
}

// Entries this page could not write to browser storage, null once removed. They
// keep its drafts and the 20-draft bound working until a later write saves them.
const unsaved = new Map<string, { entry: DraftIndexEntry | null; editedAt: number }>();
const saveListeners = new Set<() => void>();

export function registerDraftIndexSavedListener(listener: () => void) {
  saveListeners.add(listener);
}

export function hasUnsavedDraftIndex(agentId: string) {
  return unsaved.has(agentId);
}

export function clearUnsavedDraftIndexForTests() {
  unsaved.clear();
}

// readIndex includes the unsaved entries, so one successful write saves them all.
function writeIndex(index: DraftIndex) {
  localStorage.setItem(indexKey, JSON.stringify(index));
  if (!unsaved.size) return;
  unsaved.clear();
  saveListeners.forEach((listener) => listener());
}

function keepUnsaved(index: DraftIndex, previous: DraftIndex, ids: string[]) {
  const saved = readSavedIndex();
  for (const id of ids) {
    const entry = index[id] ?? null;
    if (!entry && saved && !saved[id]) {
      unsaved.delete(id);
      continue;
    }
    const editedAt = (entry ?? previous[id])?.editedAt;
    if (editedAt !== undefined) unsaved.set(id, { entry, editedAt });
  }
}

function notifyEvicted(agentIds: string[], evicted: boolean) {
  evictionListeners.forEach((listener) => listener(agentIds, evicted));
}

export function chatDraftRequestId(agentId: string) {
  return readIndex()[agentId]?.requestId ?? "";
}

export function hasPersistedAttachmentDraft(agentId: string) {
  const entry = readIndex()[agentId];
  return entry?.attachments === true || entry?.pending === true;
}

export function ensureAttachmentDraftIndexed(agentId: string) {
  if (unsaved.has(agentId) || !readIndex()[agentId]?.attachments) noteDraftChange(agentId, { attachments: true }, false, "index-only");
}

export function noteDraftChange(
  agentId: string,
  change: { text?: boolean; attachments?: boolean; pending?: boolean; queueEdit?: boolean },
  edited = true,
  emptyDraft: "prune" | "index-only" = "prune",
) {
  const index = readIndex();
  const previous = { ...index };
  const existing = index[agentId];
  const next: DraftIndexEntry = {
    editedAt: edited || change.queueEdit === true
      ? Math.max(Date.now(), ...Object.values(index).map((entry) => entry.editedAt + 1))
      : (existing?.editedAt ?? Date.now()),
    text: change.text ?? existing?.text ?? false,
    attachments: change.attachments ?? existing?.attachments ?? false,
    pending: change.pending ?? existing?.pending ?? false,
    queueEdit: change.queueEdit ?? existing?.queueEdit ?? false,
    requestId: edited || !existing?.requestId ? newRequestId() : existing.requestId,
  };
  const removed = !next.text && !next.attachments && !next.pending && !next.queueEdit;
  if (removed) delete index[agentId];
  else index[agentId] = next;
  const evicted = Object.entries(index)
    .sort((left, right) => right[1].editedAt - left[1].editedAt || left[0].localeCompare(right[0]))
    .slice(20)
    .map(([id]) => id);
  evicted.forEach((id) => delete index[id]);
  let failure: { reason: unknown } | undefined;
  try {
    writeIndex(index);
  } catch (reason) {
    failure = { reason };
    keepUnsaved(index, previous, [agentId, ...evicted]);
  }
  if (removed && emptyDraft === "prune") {
    pruneTextDrafts([agentId]);
    void deleteAttachmentDrafts([agentId]).catch(() => undefined);
    notifyEvicted([agentId], false);
  }
  if (evicted.length) {
    pruneTextDrafts(evicted);
    void deleteAttachmentDrafts(evicted).catch(() => undefined);
    notifyEvicted(evicted, true);
  }
  if (failure) throw failure.reason;
  return next.requestId;
}

// A definite refusal settles the draft's request ID on the server, so retrying
// the unchanged draft needs a new one (FS-03.R50).
export function renewDraftRequestId(agentId: string, refusedRequestId: string) {
  const index = readIndex();
  const entry = index[agentId];
  if (!entry || entry.requestId !== refusedRequestId) return;
  index[agentId] = { ...entry, requestId: newRequestId() };
  try {
    writeIndex(index);
  } catch (reason) {
    keepUnsaved(index, index, [agentId]);
    throw reason;
  }
}

export function preserveDraftRequestId(agentId: string) {
  return chatDraftRequestId(agentId);
}

export function ensureDraftIndexed(agentId: string, draft: { text: boolean; editedAt: number }) {
  const index = readIndex();
  if (index[agentId]) {
    if (!index[agentId].text) {
      index[agentId] = { ...index[agentId], text: draft.text, editedAt: Math.max(index[agentId].editedAt, draft.editedAt) };
      writeIndex(index);
    }
    return true;
  }
  index[agentId] = { editedAt: draft.editedAt, text: draft.text, attachments: false, requestId: newRequestId() };
  const evicted = Object.entries(index)
    .sort((left, right) => right[1].editedAt - left[1].editedAt || left[0].localeCompare(right[0]))
    .slice(20)
    .map(([id]) => id);
  evicted.forEach((id) => delete index[id]);
  writeIndex(index);
  if (evicted.length) {
    pruneTextDrafts(evicted);
    void deleteAttachmentDrafts(evicted).catch(() => undefined);
    notifyEvicted(evicted, true);
  }
  return !evicted.includes(agentId);
}

function readIndex(): DraftIndex {
  const index = readSavedIndex() ?? {};
  for (const [id, { entry, editedAt }] of unsaved) {
    // Another tab may have saved a newer edit since.
    if (index[id] && index[id].editedAt > editedAt) continue;
    if (entry) index[id] = entry;
    else delete index[id];
  }
  return index;
}

function readSavedIndex(): DraftIndex | undefined {
  try {
    const parsed: unknown = JSON.parse(localStorage.getItem(indexKey) ?? "{}");
    if (!parsed || typeof parsed !== "object" || Array.isArray(parsed)) return {};
    return Object.fromEntries(Object.entries(parsed).filter((entry): entry is [string, DraftIndexEntry] => {
      const value = entry[1];
      return !!value && typeof value === "object" && Number.isFinite(value.editedAt) && typeof value.text === "boolean" && typeof value.attachments === "boolean" && (value.pending === undefined || typeof value.pending === "boolean") && typeof value.requestId === "string";
    }));
  } catch {
    return undefined;
  }
}

function pruneTextDrafts(ids: string[]) {
  try {
    const parsed: unknown = JSON.parse(localStorage.getItem(textDraftKey) ?? "{}");
    if (!parsed || typeof parsed !== "object" || !("drafts" in parsed)) return;
    const drafts = (parsed as { drafts: Record<string, unknown> }).drafts;
    ids.forEach((id) => delete drafts[id]);
    localStorage.setItem(textDraftKey, JSON.stringify({ drafts }));
  } catch {
    // Text drafts keep their existing best-effort storage behavior.
  }
}

async function deleteAttachmentDrafts(ids: string[]) {
  if (typeof indexedDB === "undefined") return;
  const db = await new Promise<IDBDatabase>((resolve, reject) => {
    const request = indexedDB.open(attachmentDB, 1);
    request.onupgradeneeded = () => {
      if (!request.result.objectStoreNames.contains(attachmentStore)) request.result.createObjectStore(attachmentStore);
    };
    request.onsuccess = () => resolve(request.result);
    request.onerror = () => reject(request.error);
  });
  await new Promise<void>((resolve, reject) => {
    const tx = db.transaction(attachmentStore, "readwrite");
    const store = tx.objectStore(attachmentStore);
    ids.forEach((id) => { store.delete(id); store.delete(`pending:${id}`); });
    tx.oncomplete = () => { db.close(); resolve(); };
    tx.onerror = () => { db.close(); reject(tx.error); };
    tx.onabort = () => { db.close(); reject(tx.error); };
  });
}

function newRequestId() {
  return typeof crypto !== "undefined" && "randomUUID" in crypto ? crypto.randomUUID() : `${Date.now()}-${Math.random().toString(36).slice(2)}`;
}
