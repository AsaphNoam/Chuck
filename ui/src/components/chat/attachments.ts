import { useLayoutEffect, useRef, useState } from "react";
import type { AttachmentCapabilities, AttachmentDescriptor } from "../../api/types";
import { clearUnsavedDraftIndexForTests, ensureAttachmentDraftIndexed, hasUnsavedDraftIndex, noteDraftChange, registerDraftEvictionListener, registerDraftIndexSavedListener } from "./draftIndex";
import { reportBrowserDiagnostic } from "../../lib/browserDiagnostics";
import { blobReadable } from "../../lib/readableBlob";
import { folderArchive } from "./folderArchive";
export { chatDraftRequestId } from "./draftIndex";
export { hasPersistedAttachmentDraft } from "./draftIndex";

export type DraftAttachment = {
  id: string;
  name: string;
  type: string;
  size: number;
  blob: Blob;
};

const nativeImageTypes = new Set(["image/png", "image/jpeg", "image/webp", "image/gif"]);
const maxFiles = 10;
const maxFileBytes = 10 * 1024 * 1024;
const maxMessageBytes = 25 * 1024 * 1024;
const dbName = "chuck-chat-attachments";
const dbVersion = 1;
const draftsInMemory = new Map<string, DraftAttachment[]>();
const pendingInMemory = new Map<string, PendingAttachmentSend | null>();
const draftVersions = new Map<string, number>();
const writeQueues = new Map<string, Promise<void>>();
const draftListeners = new Map<string, Set<(files: DraftAttachment[]) => void>>();
// The draft version whose save failed. Any later edit or eviction outdates it.
const failedSaves = new Map<string, { version: number; reason: "index" | "bytes" }>();
const saveFailureListeners = new Set<() => void>();
const pendingClearListeners = new Map<string, Set<(requestId: string) => void>>();

registerDraftIndexSavedListener(() => {
  for (const [agentId, failure] of failedSaves) {
    if (failure.reason === "index") failedSaves.delete(agentId);
  }
  saveFailureListeners.forEach((listener) => listener());
});

export function subscribePendingSendCleared(agentId: string, listener: (requestId: string) => void) {
  const listeners = pendingClearListeners.get(agentId) ?? new Set();
  listeners.add(listener);
  pendingClearListeners.set(agentId, listeners);
  return () => { listeners.delete(listener); if (!listeners.size) pendingClearListeners.delete(agentId); };
}

export function clearAttachmentDraftCacheForTests() {
  draftsInMemory.clear();
  pendingInMemory.clear();
  failedSaves.clear();
  clearUnsavedDraftIndexForTests();
}

export function subscribeAttachmentSaveFailures(listener: () => void) {
  saveFailureListeners.add(listener);
  return () => { saveFailureListeners.delete(listener); };
}

/** Whether browser storage failed to save the files this agent has now. */
export function attachmentSaveFailed(agentId: string) {
  const failure = failedSaves.get(agentId);
  return !!failure && failure.version === draftVersions.get(agentId);
}

/** Records how saving the agent's current files ends, for every composer that
 * shows them. Call it in the same step as the edit it saves. */
export function trackAttachmentSave(agentId: string, files: DraftAttachment[], indexed: boolean, write: Promise<void>) {
  const version = draftVersions.get(agentId) ?? 0;
  const settle = (reason: "index" | "bytes" | null) => {
    if ((draftVersions.get(agentId) ?? 0) !== version) return;
    // An accepted Send may have taken the files this write was saving.
    if (reason && files.length && !draftsInMemory.get(agentId)?.length) return;
    if (reason) failedSaves.set(agentId, { version, reason });
    else failedSaves.delete(agentId);
    saveFailureListeners.forEach((listener) => listener());
  };
  if (!indexed) settle("index");
  // Saving the bytes retries the index. With no files left there is nothing to lose.
  void write.then(() => { if (!files.length || !hasUnsavedDraftIndex(agentId)) settle(null); }, () => settle("bytes"));
}

export function subscribeAttachmentDraft(agentId: string, listener: (files: DraftAttachment[]) => void) {
  const listeners = draftListeners.get(agentId) ?? new Set();
  listeners.add(listener);
  draftListeners.set(agentId, listeners);
  return () => { listeners.delete(listener); if (!listeners.size) draftListeners.delete(agentId); };
}

function setAttachmentCache(agentId: string, files: DraftAttachment[]) {
  draftsInMemory.set(agentId, files);
  draftVersions.set(agentId, (draftVersions.get(agentId) ?? 0) + 1);
  failedSaves.delete(agentId);
  draftListeners.get(agentId)?.forEach((listener) => listener(files));
}

function forgetEvictedDrafts(agentIds: string[]) {
  for (const agentId of agentIds) {
    draftsInMemory.delete(agentId);
    pendingInMemory.delete(agentId);
    draftVersions.set(agentId, (draftVersions.get(agentId) ?? 0) + 1);
    failedSaves.delete(agentId);
    draftListeners.get(agentId)?.forEach((listener) => listener([]));
    void queueDraftWrite(agentId, (store) => { store.delete(agentId); store.delete(`pending:${agentId}`); }).catch(() => undefined);
  }
}

registerDraftEvictionListener(forgetEvictedDrafts);

export function isPreviewImage(file: Pick<DraftAttachment, "type">) {
  return nativeImageTypes.has(file.type.toLowerCase());
}

export function addFiles(current: DraftAttachment[], files: FileList | File[], source: "picker" | "paste" | "drop" = "picker", limits?: Partial<AttachmentCapabilities>) {
  const countLimit = limits?.max_files ?? maxFiles;
  const fileLimit = limits?.max_file_bytes ?? maxFileBytes;
  const totalLimit = limits?.max_total_bytes ?? maxMessageBytes;
  const accepted = [...current];
  const errors: string[] = [];
  for (const file of Array.from(files)) {
    if (source === "paste" && !file.type.toLowerCase().startsWith("image/")) continue;
    if (file.type && limits?.mime_types && !limits.mime_types.includes(file.type.toLowerCase())) {
      errors.push(`${file.name || "File"} has a type this session does not accept.`);
      continue;
    }
    if (accepted.length >= countLimit) {
      errors.push(`A message can include up to ${countLimit} files.`);
      break;
    }
    if (file.size > fileLimit) {
      errors.push(`${file.name || "File"} is larger than ${formatLimit(fileLimit)}.`);
      continue;
    }
    if (accepted.reduce((size, item) => size + item.size, 0) + file.size > totalLimit) {
      errors.push(`${file.name || "File"} would put this message over ${formatLimit(totalLimit)}.`);
      continue;
    }
    // An empty file's bytes are known, so Send never reopens it: a browser
    // cannot prove an empty file readable and may fail it in the request.
    const blob = file.size === 0 ? new Blob([], { type: file.type }) : file;
    accepted.push({ id: newId(), name: file.name || "Pasted image", type: file.type || "application/octet-stream", size: file.size, blob });
  }
  return { files: accepted, errors };
}

const maxPendingDropItems = 20;
const dropQueueFull = "Too many dropped items to read at once. Drop the remaining items again when reading finishes.";
const moreDropErrors = "Additional dropped items were refused.";
type DropCandidate = File | FileSystemEntry | null;

type DropQueue = {
  controller: AbortController;
  items: DropCandidate[];
  running: boolean;
};

export function useDroppedFiles(
  agentId: string,
  count: () => number,
  countLimit: number | undefined,
  admit: (file: File) => string[],
) {
  const [reading, setReading] = useState(false);
  const [errors, setErrors] = useState<string[]>([]);
  const queueRef = useRef<DropQueue | null>(null);
  countLimit ??= maxFiles;
  const callbacks = useRef({ count, countLimit, admit });
  callbacks.current = { count, countLimit, admit };

  useLayoutEffect(() => {
    const queue: DropQueue = { controller: new AbortController(), items: [], running: false };
    queueRef.current = queue;
    setReading(false);
    setErrors([]);
    return () => {
      queueRef.current = null;
      queue.items.length = 0;
      queue.controller.abort();
    };
  }, [agentId]);

  const fullLimit = () => {
    const { count, countLimit } = callbacks.current;
    return count() >= countLimit ? countLimit : undefined;
  };

  const refuse = (reason: string) => {
    const message = reason.replace(/[\u0000-\u001f\u007f]/g, " ").slice(0, 400);
    setErrors((previous) => {
      if (previous.includes(message)) return previous;
      if (previous.length < maxFiles) return [...previous, message];
      if (previous.length === maxFiles) return [...previous, moreDropErrors];
      return previous;
    });
  };

  const run = async (queue: DropQueue) => {
    const { signal } = queue.controller;
    queue.running = true;
    setReading(true);
    try {
      while (queue.items.length && !signal.aborted) {
        const limit = fullLimit();
        if (limit !== undefined) {
          refuse(`A message can include up to ${limit} files.`);
          break;
        }
        // Keep the active entry in the queue so it counts against capacity.
        const candidate = queue.items[0];
        const directory = candidate && "isDirectory" in candidate;
        try {
          const file = directory ? await folderArchive(candidate, signal) : candidate;
          if (!directory && (!file || !(await blobReadable(file)))) {
            throw new Error("Could not read dropped file.");
          }
          if (!signal.aborted && file) callbacks.current.admit(file).forEach(refuse);
        } catch (reason) {
          if (!signal.aborted) {
            refuse(directory
              ? `${candidate.name.slice(0, 160)}: ${reason instanceof Error ? reason.message : "Folder could not be read."}`
              : `${candidate?.name || "A dropped item"} could not be read, so it was not attached.`);
            reportBrowserDiagnostic("attachment_refused", { failure: directory ? "directory" : "unreadable" });
          }
        }
        queue.items.shift();
      }
    } finally {
      queue.items.length = 0;
      queue.running = false;
      if (!signal.aborted) setReading(false);
    }
  };

  const drop = (transfer: DataTransfer) => {
    const queue = queueRef.current;
    if (!queue) return;
    if (!queue.running) setErrors([]);
    const limit = fullLimit();
    if (limit !== undefined) {
      refuse(`A message can include up to ${limit} files.`);
      return;
    }

    // DataTransfer grants access only during the event. Queue entry handles,
    // never the transfer or already-started archive promises.
    const items = transfer.items;
    if (items?.length) {
      for (const item of items) {
        if (item.kind !== "file") continue;
        if (queue.items.length >= maxPendingDropItems) {
          refuse(dropQueueFull);
          break;
        }
        try {
          const entry = item.webkitGetAsEntry?.();
          queue.items.push(entry?.isDirectory ? entry : item.getAsFile());
        } catch {
          queue.items.push(null);
        }
      }
    } else {
      for (const file of transfer.files) {
        if (queue.items.length >= maxPendingDropItems) {
          refuse(dropQueueFull);
          break;
        }
        queue.items.push(file);
      }
    }
    if (!queue.running && queue.items.length) void run(queue);
  };

  return { drop, reading, errors, clearErrors: () => { if (!queueRef.current?.running) setErrors([]); } };
}

export const DROP_READING_NOTICE = "Reading dropped files… wait before sending.";
export const ATTACHMENT_RESTORE_NOTICE = "Wait for saved attachments to finish restoring, then try attaching again.";

function formatLimit(bytes: number) {
  return bytes >= 1024 * 1024 ? `${Math.round(bytes / 1024 / 1024)} MiB` : `${Math.round(bytes / 1024)} KiB`;
}

export function newRequestId() {
  return newId();
}

function newId() {
  return typeof crypto !== "undefined" && "randomUUID" in crypto ? crypto.randomUUID() : `${Date.now()}-${Math.random().toString(36).slice(2)}`;
}

type PersistedEntry = { id: string; name: string; type: string; size: number; blob: Blob };
type PersistedDraft = { entries: PersistedEntry[] };

function openDB(): Promise<IDBDatabase> {
  return new Promise((resolve, reject) => {
    if (typeof indexedDB === "undefined") return reject(new Error("IndexedDB is unavailable"));
    const request = indexedDB.open(dbName, dbVersion);
    request.onupgradeneeded = () => {
      if (!request.result.objectStoreNames.contains("drafts")) request.result.createObjectStore("drafts");
    };
    request.onsuccess = () => resolve(request.result);
    request.onerror = () => reject(request.error ?? new Error("Could not open attachment storage"));
  });
}

// Draft handoffs share the draft database. A read/modify/write keeps the
// transfer, editable text and any Send reservation under one tab-safe fence.
export async function updateChatDraftRecord<T>(agentId: string, update: (record: T | undefined) => T): Promise<T> {
  const db = await openDB();
  return new Promise((resolve, reject) => {
    const tx = db.transaction("drafts", "readwrite");
    const store = tx.objectStore("drafts");
    const key = `chat:${agentId}`;
    const read = store.get(key);
    let next: T;
    let failure: unknown;
    read.onsuccess = () => {
      try {
        next = update(read.result as T | undefined);
        // An update that leaves no record writes nothing.
        if (next !== undefined) store.put(next, key);
      } catch (reason) {
        failure = reason;
        tx.abort();
      }
    };
    tx.oncomplete = () => { db.close(); resolve(next); };
    tx.onabort = () => { db.close(); reject(failure ?? tx.error ?? new Error("Chat draft could not be saved")); };
  });
}

// Removes the shared draft record for a deleted conversation.
export function deleteChatDraftRecord(agentId: string) {
  return transact<undefined>("readwrite", (store) => store.delete(`chat:${agentId}`));
}

export function readChatDraftRecord<T>(agentId: string) {
  return transact<T | undefined>("readonly", (store) => store.get(`chat:${agentId}`));
}

function storageUnavailable(error: unknown) {
  return error instanceof Error && error.message === "IndexedDB is unavailable";
}

async function transact<T>(mode: IDBTransactionMode, operation: (store: IDBObjectStore) => IDBRequest<T>): Promise<T> {
  const db = await openDB();
  return new Promise((resolve, reject) => {
    const tx = db.transaction("drafts", mode);
    const request = operation(tx.objectStore("drafts"));
    let result: T;
    let requestFailed = false;
    request.onsuccess = () => { result = request.result; };
    request.onerror = () => { requestFailed = true; };
    tx.oncomplete = () => {
      db.close();
      if (requestFailed) reject(request.error ?? new Error("Attachment storage failed"));
      else resolve(result!);
    };
    tx.onerror = () => { db.close(); reject(tx.error ?? new Error("Attachment storage failed")); };
    tx.onabort = () => { db.close(); reject(tx.error ?? new Error("Attachment storage failed")); };
  });
}

export async function restoreAttachments(agentId: string): Promise<DraftAttachment[]> {
  const remembered = draftsInMemory.get(agentId);
  if (remembered) return remembered;
  const versionAtRead = draftVersions.get(agentId) ?? 0;
  let persisted: PersistedDraft | undefined;
  try {
    persisted = await transact<PersistedDraft | undefined>("readonly", (store) => store.get(agentId));
  } catch (error) {
    if (storageUnavailable(error)) {
      if ((draftVersions.get(agentId) ?? 0) === versionAtRead) setAttachmentCache(agentId, []);
      return [];
    }
    throw error;
  }
  const updatedWhileReading = draftsInMemory.get(agentId);
  if (updatedWhileReading) return updatedWhileReading;
  if ((draftVersions.get(agentId) ?? 0) !== versionAtRead) return draftsInMemory.get(agentId) ?? [];
  if (!persisted) {
    setAttachmentCache(agentId, []);
    return [];
  }
  if (!Array.isArray(persisted.entries) || persisted.entries.length > maxFiles) throw new Error("Saved attachments could not be restored safely.");
  let total = 0;
  const files = persisted.entries.map((entry) => {
    if (!entry || typeof entry.id !== "string" || typeof entry.name !== "string" || typeof entry.type !== "string" || !(entry.blob instanceof Blob)) {
      throw new Error("Saved attachments could not be restored safely.");
    }
    const size = entry.blob.size;
    total += size;
    if (size > maxFileBytes || total > maxMessageBytes || size !== entry.size) throw new Error("Saved attachments exceed the current size limits.");
    return { id: entry.id, name: entry.name, type: entry.type, size, blob: entry.blob };
  });
  setAttachmentCache(agentId, files);
  return files;
}

export function rememberAttachments(agentId: string, files: DraftAttachment[]) {
  setAttachmentCache(agentId, files);
}

export async function persistAttachments(agentId: string, files: DraftAttachment[]): Promise<void> {
  const version = draftVersions.get(agentId) ?? 0;
  await queueDraftWrite(agentId, (store) => {
    if ((draftVersions.get(agentId) ?? 0) !== version) return;
    if (files.length === 0) store.delete(agentId);
    else {
      const write = store.put({ entries: files.map(({ id, name, type, size, blob }) => ({ id, name, type, size, blob })) }, agentId);
      write.onsuccess = () => {
        if ((draftVersions.get(agentId) ?? 0) !== version) return;
        // The request runs under the write lock. An earlier cleanup may have
        // cleared the index while this transaction was waiting for that lock.
        try { ensureAttachmentDraftIndexed(agentId); } catch { /* Still save the bytes. */ }
      };
    }
  });
}

export function touchAttachmentDraft(agentId: string, files: DraftAttachment[], hasText = false, edited = true) {
  setAttachmentCache(agentId, files);
  try {
    noteDraftChange(agentId, { text: hasText, attachments: files.length > 0 }, edited);
    return true;
  } catch {
    return false;
  }
}

export async function removeAcceptedAttachments(agentId: string, acceptedIds: string[]) {
  const restored = await restoreAttachments(agentId);
  const existing = draftsInMemory.get(agentId) ?? restored;
  const accepted = new Set(acceptedIds);
  const remaining = existing.filter((file) => !accepted.has(file.id));
  // Remove sent files from this tab immediately. Let an already queued edit
  // reach storage so the following transaction can filter that edit too.
  draftsInMemory.set(agentId, remaining);
  if (!remaining.length) failedSaves.delete(agentId);
  draftListeners.get(agentId)?.forEach((listener) => listener(remaining));
  await queueDraftWrite(agentId, (store) => {
    const read = store.get(agentId);
    read.onsuccess = () => {
      const saved = read.result as PersistedDraft | undefined;
      if (!Array.isArray(saved?.entries)) return;
      const entries = saved.entries.filter((file) => !accepted.has(file?.id));
      if (entries.length === saved.entries.length) return;
      if (entries.length) store.put({ entries }, agentId);
      else store.delete(agentId);
    };
  });
  // Project the committed selection under the same store's write lock. An
  // empty index entry here must not schedule another, unconditional delete.
  await queueDraftWrite(agentId, (store) => {
    const read = store.get(agentId);
    read.onsuccess = () => {
      const saved = read.result as PersistedDraft | undefined;
      try { noteDraftChange(agentId, { attachments: !!saved?.entries?.length }, false, "index-only"); }
      catch { /* The durable selection is already settled. */ }
    };
  });
  return remaining;
}

export async function discardAttachmentDraft(agentId: string) {
  touchAttachmentDraft(agentId, [], false, false);
  pendingInMemory.set(agentId, null);
  await queueDraftWrite(agentId, (store) => { store.delete(agentId); store.delete(`pending:${agentId}`); });
}

function queueDraftWrite(agentId: string, operation: (store: IDBObjectStore) => void | IDBRequest) {
  const previous = writeQueues.get(agentId) ?? Promise.resolve();
  const next = previous.catch(() => undefined).then(async () => {
    const db = await openDB();
    await new Promise<void>((resolve, reject) => {
      const tx = db.transaction("drafts", "readwrite");
      operation(tx.objectStore("drafts"));
      tx.oncomplete = () => { db.close(); resolve(); };
      tx.onerror = () => { db.close(); reject(tx.error ?? new Error("Attachment storage failed")); };
      tx.onabort = () => { db.close(); reject(tx.error ?? new Error("Attachment storage failed")); };
    });
  });
  writeQueues.set(agentId, next);
  void next.finally(() => { if (writeQueues.get(agentId) === next) writeQueues.delete(agentId); }).catch(() => undefined);
  return next;
}

export function attachmentErrorForStorage() {
  return "Attachments are available until this page closes, but browser storage could not save them.";
}

export type AttachmentMessage = { text: string; attachments: AttachmentDescriptor[] };
// draftMark is the shared draft identity and revision the Send submitted, so
// its later cleanup cannot clear a newer revision saved by another tab.
export type PendingAttachmentSend = { text: string; files: DraftAttachment[]; requestId: string; draftRequestId?: string; steer: boolean; revision: number; retryable?: boolean; draftMark?: { draftId: string; revision: number } };

export async function persistPendingAttachmentSend(agentId: string, pending: PendingAttachmentSend) {
  pendingInMemory.set(agentId, pending);
  await queueDraftWrite(agentId, (store) => store.put({
    ...pending,
    files: pending.files.map(({ id, name, type, size, blob }) => ({ id, name, type, size, blob })),
  }, `pending:${agentId}`));
  noteDraftChange(agentId, { pending: true }, false);
}

export async function restorePendingAttachmentSend(agentId: string): Promise<PendingAttachmentSend | null> {
  let value: PendingAttachmentSend | undefined;
  try {
    value = await transact<PendingAttachmentSend | undefined>("readonly", (store) => store.get(`pending:${agentId}`));
  } catch (error) {
    if (storageUnavailable(error)) return pendingInMemory.get(agentId) ?? null;
    throw error;
  }
  if (pendingInMemory.has(agentId)) return pendingInMemory.get(agentId) ?? null;
  if (!value) return null;
  if (typeof value.text !== "string" || typeof value.requestId !== "string" || !value.requestId || !Array.isArray(value.files) || value.files.length > maxFiles) {
    throw new Error("Saved message could not be restored safely.");
  }
  let total = 0;
  const files = value.files.map((file) => {
    if (!file || typeof file.id !== "string" || typeof file.name !== "string" || typeof file.type !== "string" || !(file.blob instanceof Blob) || file.blob.size > maxFileBytes) throw new Error("Saved message could not be restored safely.");
    total += file.blob.size;
    return { id: file.id, name: file.name, type: file.type, size: file.blob.size, blob: file.blob };
  });
  if (total > maxMessageBytes) throw new Error("Saved message could not be restored safely.");
  const mark = value.draftMark;
  const draftMark = mark && typeof mark.draftId === "string" && Number.isFinite(mark.revision) ? { draftId: mark.draftId, revision: mark.revision } : undefined;
  return { text: value.text, files, requestId: value.requestId, draftRequestId: value.draftRequestId, steer: value.steer === true, revision: value.revision, retryable: value.retryable !== false, draftMark };
}

export async function clearPendingAttachmentSend(agentId: string, requestId?: string) {
  const current = pendingInMemory.get(agentId);
  if (requestId && current && current.requestId !== requestId) return;
  // This page knows the receipt is settled even when storage cannot be written.
  if (current) pendingInMemory.set(agentId, null);
  if (requestId) pendingClearListeners.get(agentId)?.forEach((listener) => listener(requestId));
  let cleared = !requestId;
  await queueDraftWrite(agentId, (store) => {
    if (!requestId) { store.delete(`pending:${agentId}`); return; }
    const request = store.get(`pending:${agentId}`);
    request.onsuccess = () => {
      const stored = request.result as PendingAttachmentSend | undefined;
      if (!stored || stored.requestId === requestId) { store.delete(`pending:${agentId}`); cleared = true; }
    };
  });
  if (!cleared) return;
  const latest = pendingInMemory.get(agentId);
  if (!latest || latest.requestId === requestId) pendingInMemory.set(agentId, null);
  noteDraftChange(agentId, { pending: false }, false, "index-only");
}
