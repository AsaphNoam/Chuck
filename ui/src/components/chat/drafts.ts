import { ensureDraftIndexed, noteDraftChange, registerDraftEvictionListener } from "./draftIndex";
import { clearSentQueuedText, currentQueuedDraft, deleteQueuedDraft, evictQueuedText, openQueuedDraft, resetQueuedText, updateQueuedText, type DraftMark } from "./queueDraft";

const storageKey = "chuck-chat-drafts";
const maxDrafts = 20;

type Draft = { text: string; editedAt: number };
type StoredDrafts = Record<string, Draft>;

// Per-agent edit counter, bumped on every draft mutation. An in-flight prompt
// captures it before sending so its completion can tell whether the draft it
// submitted is still current, or a newer same-agent draft has replaced it and
// must be left untouched (INV §1/§5). It lives in memory only: an in-flight
// request cannot outlive a page reload, so a fresh process starting at zero is
// correct.
const revisions: Record<string, number> = {};
// The text this page last gave each agent's composer. Storage is best-effort,
// so a restore merges with this rather than a possibly stale or missing
// persisted copy (FS-03.R90, INV §1).
const live: Record<string, string> = {};
// Eviction from the 20-draft index drops the cached text and the shared durable
// text, whichever tab evicts it, so it cannot reappear (FS-03.R36, TS-08.R186).
// A caller's own removal already settled its draft. Revisions are left alone
// so an in-flight send's fence is unchanged.
registerDraftEvictionListener((agentIds, evicted) => {
  for (const agentId of agentIds) {
    delete live[agentId];
    if (evicted) evictQueuedText(agentId);
  }
});
const listeners = new Map<string, Set<(text: string) => void>>();

// Listeners hear drafts written outside their own composer: a clear after send,
// or a withdrawn held message coming back (FS-03.R90).
export function subscribeChatDraft(agentId: string, listener: (text: string) => void) {
  const subscribers = listeners.get(agentId) ?? new Set<(text: string) => void>();
  subscribers.add(listener);
  listeners.set(agentId, subscribers);
  return () => {
    subscribers.delete(listener);
    if (!subscribers.size) listeners.delete(agentId);
  };
}

export function clearChatDraftCacheForTests() {
  for (const agentId of Object.keys(live)) delete live[agentId];
}

function notifyDraft(agentId: string, text: string) {
  listeners.get(agentId)?.forEach((listener) => listener(text));
}

export function chatDraftRevision(agentId: string): number {
  return revisions[agentId] ?? 0;
}

export function bumpChatDraftRevision(agentId: string): number {
  revisions[agentId] = chatDraftRevision(agentId) + 1;
  return revisions[agentId];
}

export function getChatDraft(agentId: string): string {
  if (currentQueuedDraft(agentId) && agentId in live) return live[agentId];
  const drafts = readDrafts();
  return drafts[agentId]?.text ?? "";
}

export function activateQueueDraftStorage(agentId: string, error: (error: unknown) => void) {
  openQueuedDraft(agentId, live[agentId] ?? getChatDraft(agentId), text => {
    live[agentId] = text;
    bumpChatDraftRevision(agentId);
    notifyDraft(agentId, text);
  }, error);
}

export function setChatDraft(agentId: string, text: string, span?: { from: number; to: number }) {
  live[agentId] = text;
  try {
    noteDraftChange(agentId, { text: text !== "" });
  } catch {
    // Draft persistence remains best-effort, matching the existing text draft contract.
  }
  if (updateQueuedText(agentId, text, span)) {
    bumpChatDraftRevision(agentId);
    return true;
  }
  const drafts = readDrafts();
  if (text === "") {
    delete drafts[agentId];
  } else {
    const newest = Math.max(Date.now(), ...Object.values(drafts).map((draft) => draft.editedAt + 1));
    drafts[agentId] = { text, editedAt: newest };
  }
  bumpChatDraftRevision(agentId);
  return writeDrafts(drafts);
}

export function discardChatDraft(agentId: string) {
  live[agentId] = "";
  try {
    noteDraftChange(agentId, { text: false });
  } catch {
    // Keep the in-memory cleanup working when browser storage is unavailable.
  }
  if (currentQueuedDraft(agentId)) {
    resetQueuedText(agentId);
    return;
  }
  const drafts = readDrafts();
  delete drafts[agentId];
  bumpChatDraftRevision(agentId);
  writeDrafts(drafts);
  notifyDraft(agentId, "");
}

// A deleted conversation drops its draft from every store, including the
// shared record a tab that never opened it still holds.
export function removeChatDraft(agentId: string) {
  void deleteQueuedDraft(agentId).catch(() => undefined);
  try {
    noteDraftChange(agentId, { queueEdit: false }, false);
  } catch {
    // The durable record is still removed when the browser index is unavailable.
  }
  discardChatDraft(agentId);
}

// An accepted Send clears only the draft it submitted. With shared draft
// storage the clear is decided against the durable record inside its write,
// so a newer draft or withdrawal saved by another tab survives (FS-03.R36/R133,
// TS-08.R186). It reports whether the submitted draft was cleared.
export async function clearSentChatDraft(agentId: string, text: string, mark: DraftMark | undefined) {
  if (!mark && !currentQueuedDraft(agentId) && typeof indexedDB === "undefined") {
    discardChatDraft(agentId);
    return true;
  }
  // Without the submitted identity, a same-text newer revision is
  // indistinguishable from the sent draft, so it is kept.
  if (!mark) return false;
  const cleared = await clearSentQueuedText(agentId, text, mark);
  if (cleared) {
    try {
      noteDraftChange(agentId, { text: false });
    } catch {
      // The index is best-effort; the durable record is already settled.
    }
  }
  return cleared;
}

// A withdrawn held message returns as the person's own text. Anything typed
// since stays after it, so neither is lost (FS-03.R90).
export function restoreChatDraft(agentId: string, text: string) {
  const current = live[agentId] ?? getChatDraft(agentId);
  const next = current ? `${text}\n\n${current}` : text;
  const saved = setChatDraft(agentId, next);
  notifyDraft(agentId, next);
  return saved;
}

// An in-flight Send hides the draft in the composer without removing it.
export function republishChatDraft(agentId: string, text: string, revision: number) {
  if (chatDraftRevision(agentId) === revision) notifyDraft(agentId, text);
}


function readDrafts(): StoredDrafts {
  try {
    const raw = window.localStorage.getItem(storageKey);
    if (!raw) return {};
    const parsed: unknown = JSON.parse(raw);
    if (!isStoredDrafts(parsed)) return {};
    const drafts = pruneDrafts(parsed.drafts);
    let removed = false;
    Object.entries(drafts).sort((left, right) => right[1].editedAt - left[1].editedAt).forEach(([agentId, draft]) => {
      try {
        if (!ensureDraftIndexed(agentId, { text: true, editedAt: draft.editedAt })) { delete drafts[agentId]; removed = true; }
      } catch { /* Index migration must not hide a readable text draft. */ }
    });
    if (removed) writeDrafts(drafts);
    // Rehydration enforces the same retention bound as writes.
    if (Object.keys(drafts).length !== Object.keys(parsed.drafts).length) writeDrafts(drafts);
    return drafts;
  } catch {
    return {};
  }
}

function writeDrafts(drafts: StoredDrafts) {
  try {
    window.localStorage.setItem(storageKey, JSON.stringify({ drafts: pruneDrafts(drafts) }));
    return true;
  } catch {
    // Browser storage is optional: persistence failure must never block typing or Send.
    return false;
  }
}

function pruneDrafts(drafts: StoredDrafts): StoredDrafts {
  return Object.fromEntries(
    Object.entries(drafts)
      .sort(([leftId, left], [rightId, right]) => right.editedAt - left.editedAt || leftId.localeCompare(rightId))
      .slice(0, maxDrafts),
  );
}

function isStoredDrafts(value: unknown): value is { drafts: StoredDrafts } {
  if (!value || typeof value !== "object" || !("drafts" in value)) return false;
  const drafts = value.drafts;
  return !!drafts && typeof drafts === "object" && Object.values(drafts).every(isDraft);
}

function isDraft(value: unknown): value is Draft {
  return !!value && typeof value === "object" &&
    "text" in value && typeof value.text === "string" && value.text !== "" &&
    "editedAt" in value && typeof value.editedAt === "number" && Number.isFinite(value.editedAt);
}
