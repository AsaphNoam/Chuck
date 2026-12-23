import { useRef, useState } from "react";
import type { AttachmentCapabilities, AttachmentDescriptor } from "../../api/types";
import { noteDraftChange, registerDraftEvictionListener } from "./draftIndex";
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
const pendingClearListeners = new Map<string, Set<(requestId: string) => void>>();

export function subscribePendingSendCleared(agentId: string, listener: (requestId: string) => void) {
  const listeners = pendingClearListeners.get(agentId) ?? new Set();
  listeners.add(listener);
  pendingClearListeners.set(agentId, listeners);
  return () => { listeners.delete(listener); if (!listeners.size) pendingClearListeners.delete(agentId); };
}

export function clearAttachmentDraftCacheForTests() {
  draftsInMemory.clear();
  pendingInMemory.clear();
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
  draftListeners.get(agentId)?.forEach((listener) => listener(files));
}

function forgetEvictedDrafts(agentIds: string[]) {
  for (const agentId of agentIds) {
    draftsInMemory.delete(agentId);
    pendingInMemory.delete(agentId);
    draftVersions.set(agentId, (draftVersions.get(agentId) ?? 0) + 1);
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

export const FOLDER_DROP_ERROR = "Folder could not be read or exceeds the attachment limits.";

// A drop admits only items proven to be readable files. Folder entries are
// classified before the first await, while the browser still exposes them;
// archived before admission; other items must yield a byte. Refused items leave
// sibling files and typed text alone (FS-03.R86).
export async function readDroppedFiles(transfer: DataTransfer): Promise<{ files: File[]; errors: string[] }> {
  const candidates: Promise<File | null>[] = [];
  const errors: string[] = [];
  const items = Array.from(transfer.items ?? []).filter((item) => item.kind === "file");
  if (items.length) {
    if (items.length > maxFiles) errors.push(`A message can include up to ${maxFiles} files or folder archives.`);
    for (const item of items.slice(0, maxFiles)) {
      const entry = typeof item.webkitGetAsEntry === "function" ? item.webkitGetAsEntry() : null;
      if (entry?.isDirectory) {
        candidates.push(folderArchive(entry).catch((reason: unknown) => {
          errors.push(reason instanceof Error ? `${entry.name}: ${reason.message}` : FOLDER_DROP_ERROR);
          reportBrowserDiagnostic("attachment_refused", { failure: "directory" });
          return null;
        }));
        continue;
      }
      const file = item.getAsFile();
      if (file) candidates.push(Promise.resolve(file));
    }
  } else {
    candidates.push(...Array.from(transfer.files, file => Promise.resolve(file)));
  }
  const resolved = (await Promise.all(candidates)).filter((file): file is File => file !== null);
  const readable = await Promise.all(resolved.map(blobReadable));
  const files = resolved.filter((file, index) => {
    if (readable[index]) return true;
    errors.push(`${file.name || "A dropped item"} could not be read, so it was not attached.`);
    reportBrowserDiagnostic("attachment_refused", { failure: "unreadable" });
    return false;
  });
  return { files, errors };
}

// Drops are read concurrently but admitted in drop order, one at a time, so
// overlapping drops all land. `reading` holds Send and Steer until every
// dropped item is admitted or refused.
export function useDroppedFiles(agentId: string, accept: (files: File[], errors: string[]) => void) {
  const [pending, setPending] = useState(0);
  const chain = useRef<Promise<void>>(Promise.resolve());
  const currentAgent = useRef(agentId);
  currentAgent.current = agentId;
  const acceptRef = useRef(accept);
  acceptRef.current = accept;
  const drop = (transfer: DataTransfer) => {
    const forAgent = agentId;
    const read = readDroppedFiles(transfer);
    setPending((count) => count + 1);
    chain.current = chain.current
      .then(() => read)
      .then(({ files, errors }) => { if (forAgent === currentAgent.current) acceptRef.current(files, errors); })
      .catch(() => undefined)
      .finally(() => setPending((count) => count - 1));
  };
  return { drop, reading: pending > 0 };
}

export const DROP_READING_NOTICE = "Reading dropped files… wait before sending.";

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
    else store.put({ entries: files.map(({ id, name, type, size, blob }) => ({ id, name, type, size, blob })) }, agentId);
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

export async function removeAcceptedAttachments(agentId: string, acceptedIds: string[], hasText: boolean) {
  const restored = await restoreAttachments(agentId);
  const existing = draftsInMemory.get(agentId) ?? restored;
  const accepted = new Set(acceptedIds);
  const remaining = existing.filter((file) => !accepted.has(file.id));
  touchAttachmentDraft(agentId, remaining, hasText, false);
  await persistAttachments(agentId, remaining);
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

// A 4xx answer (other than a timeout) means the server refused the send before
// consuming it, so the draft stays but there is no unconfirmed send to retry.
export function isDefiniteSendRefusal(error: unknown) {
  const status = error && typeof error === "object" && "status" in error ? (error as { status?: unknown }).status : undefined;
  const code = error && typeof error === "object" && "code" in error ? (error as { code?: unknown }).code : undefined;
  return code !== "delivery_uncertain" && typeof status === "number" && status >= 400 && status < 500 && status !== 408;
}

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
  noteDraftChange(agentId, { pending: false }, false);
}
