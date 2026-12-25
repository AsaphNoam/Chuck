import { useQueryClient } from "@tanstack/react-query";
import { useEffect, useId, useLayoutEffect, useRef, useState, type ReactNode } from "react";
import {
  editQueuedPrompt, getHeldPrompt, sendQueueHead, steerPrompt, withdrawPrompt,
  type ChatQueueEntry, type HeldPrompt, type RecoveryPrompt,
} from "../../api/client";
import { readHeldRecovery, refreshInputQueries } from "../../lib/heldMessage";
import { addFiles, newRequestId } from "./attachments";
import { DraftAttachments, MessageAttachments } from "./AttachmentView";
import { activateQueueDraftStorage } from "./drafts";
import { clearQueueEdit, readQueueEdit, saveQueueEdit, storeWithdrawnDraft, type QueueEditDraft } from "./queueDraft";
import { RecoveryOffer } from "./RecoveryOffer";
import { interpretSubmissionReply, needsRecovery } from "./submissionReply";
import { AutoGrowTextarea } from "../ui";

type RecoveryPages = {
  snapshot: HeldPrompt;
  older: RecoveryPrompt[];
  cursor?: string;
  loading?: boolean;
  error?: string;
};

function firstPage(snapshot: HeldPrompt): RecoveryPages {
  return { snapshot, older: [], cursor: snapshot.recoveries_cursor };
}

export function ChatQueue({ agentId, snapshot, phone = false, offline = false, busy = false, quotaBlocked = false, steerable = false }: {
  agentId: string;
  snapshot: HeldPrompt;
  phone?: boolean;
  offline?: boolean;
  busy?: boolean;
  quotaBlocked?: boolean;
  steerable?: boolean;
}) {
  const client = useQueryClient();
  const listId = useId();
  const root = useRef<HTMLDivElement>(null);
  const focus = useRef<HTMLElement>();
  const filePicker = useRef<HTMLInputElement>(null);
  const editField = useRef<HTMLTextAreaElement>(null);
  const focusEditor = useRef(false);
  const [expanded, setExpanded] = useState(true);
  const [edit, setEdit] = useState<QueueEditDraft>();
  const [loadingEdit, setLoadingEdit] = useState(typeof indexedDB !== "undefined");
  const editedLocally = useRef(false);
  const [error, setError] = useState("");
  const [storageError, setStorageError] = useState("");
  const [working, setWorking] = useState(false);
  const inFlight = useRef(false);
  const [pages, setPages] = useState(() => firstPage(snapshot));
  // Every accepted first page supersedes the old cursor chain, even if only
  // offers beyond its window changed. Keep the queue editor mounted.
  if (pages.snapshot !== snapshot) setPages(firstPage(snapshot));
  const nowIds = useRef(new Map<string, string>());
  const entries = snapshot.chat_queue ?? [];
  const pendingRows = entries.filter(entry => entry.delivery === "held");
  const sendingRows = entries.filter(entry => entry.delivery === "claimed");
  const first = pendingRows[0];
  const canCollapse = pendingRows.length > 1;
  const open = !canCollapse || expanded;
  const attachedEdit = entries.some(row => row.held_id === edit?.entry.held_id);
  const recoveries = snapshot.recoveries ?? [];
  const shown = [...new Map([...recoveries, ...pages.older].map(item => [item.request_id, item])).values()];

  useEffect(() => {
    activateQueueDraftStorage(agentId, reason => setStorageError(reason instanceof Error ? reason.message : "The chat draft could not be saved."));
  }, [agentId, snapshot]);
  useEffect(() => {
    if (typeof indexedDB === "undefined") return;
    let active = true;
    void readQueueEdit(agentId).then(saved => {
      if (active && !editedLocally.current) setEdit(saved);
    }, () => {
      if (active) setStorageError("Could not restore the queued message edit.");
    }).finally(() => { if (active) setLoadingEdit(false); });
    return () => { active = false; };
  }, [agentId]);
  useEffect(() => { if (!canCollapse) setExpanded(true); }, [canCollapse]);
  useEffect(() => {
    const live = new Set(entries.map(entry => `${entry.held_id}:${entry.revision}`));
    for (const key of nowIds.current.keys()) if (!live.has(key)) nowIds.current.delete(key);
  }, [entries]);
  useLayoutEffect(() => {
    if (focusEditor.current && editField.current) {
      focusEditor.current = false;
      editField.current.focus();
    }
    if (focus.current && !focus.current.isConnected && document.activeElement === document.body) {
      const next = root.current?.querySelector<HTMLElement>("button:not(:disabled), textarea:not(:disabled)");
      const composer = root.current?.closest(".chat-panel, .agent-screen, .phone-agent, main")?.querySelector<HTMLElement>(".composer textarea, .phone-composer textarea");
      (next ?? composer ?? document.querySelector<HTMLElement>(".composer textarea, .phone-composer textarea"))?.focus();
      focus.current = undefined;
    }
  });

  async function refresh() {
    await refreshInputQueries(client, agentId);
    if (!phone && !client.getQueryCache().findAll({ queryKey: ["held", agentId] }).some(query => query.isActive())) {
      await readHeldRecovery(agentId, () => true, true);
    }
  }

  async function perform(action: () => Promise<void>) {
    if (inFlight.current || offline) return;
    inFlight.current = true;
    setWorking(true);
    setError("");
    try { await action(); }
    catch (reason) { setError(reason instanceof Error ? reason.message : "Could not update queued messages."); }
    finally {
      try { await refresh(); }
      finally { inFlight.current = false; setWorking(false); }
    }
  }

  async function loadOlder(cursor: string) {
    setPages({ ...pages, loading: true, error: undefined });
    try {
      const page = await getHeldPrompt(agentId, cursor);
      setPages(current => current.snapshot === snapshot ? {
        ...current, older: [...current.older, ...(page.recoveries ?? [])],
        cursor: page.recoveries_cursor, loading: false,
      } : current);
    } catch (reason) {
      setPages(current => current.snapshot === snapshot ? {
        ...current, loading: false,
        error: reason instanceof Error ? reason.message : "Could not load older recovered messages.",
      } : current);
    }
  }

  function editRow(entry: ChatQueueEntry) {
    editedLocally.current = true;
    focusEditor.current = true;
    setError("");
    setEdit({ entry, text: entry.text, retained: entry.attachments, files: [], requestId: newRequestId() });
  }

  function changeEdit(change: Partial<Pick<QueueEditDraft, "text" | "retained" | "files">>) {
    if (!edit) return;
    const next = { ...edit, ...change, requestId: newRequestId() };
    setEdit(next);
    void saveQueueEdit(agentId, next).catch(() => setStorageError("This queued message edit could not be saved for later."));
  }

  async function finishEdit(value: QueueEditDraft) {
    if (typeof indexedDB !== "undefined") await clearQueueEdit(agentId, value.requestId);
    setEdit(undefined);
    setStorageError("");
  }

  async function cancelEdit(value: QueueEditDraft) {
    if (inFlight.current) return;
    inFlight.current = true;
    setWorking(true);
    setError("");
    try {
      await finishEdit(value);
    } catch {
      setError("Could not discard the saved edit. Try again.");
    } finally {
      inFlight.current = false;
      setWorking(false);
    }
  }

  function editor(value: QueueEditDraft, detached = false) {
    return <div className="chat-queue-editor">
      <p className={label}>{detached ? "The queued message is no longer available. Your unsaved edit is below." : "The saved version can still send until you save changes."}</p>
      {error && <p className={phone ? "phone-error" : "transcript-held-error"} role="alert">{error}</p>}
      <AutoGrowTextarea ref={editField} aria-label="Queued message text" rows={3} maxHeight="28vh" value={value.text} onChange={event => changeEdit({ text: event.target.value })} disabled={working} />
      {value.retained.map(file => <div key={file.id} className={actions}>
        <MessageAttachments agentId={agentId} attachments={[file]} />
        <button type="button" className="ad-button-secondary" onClick={() => changeEdit({ retained: value.retained.filter(item => item.id !== file.id) })} disabled={working}>Remove {file.name}</button>
      </div>)}
      <DraftAttachments files={value.files} onRemove={id => changeEdit({ files: value.files.filter(file => file.id !== id) })} disabled={working} />
      <input ref={filePicker} className="ad-visually-hidden" type="file" multiple aria-label="Choose files for the queued message" disabled={working} onChange={event => {
        const files = Array.from(event.target.files ?? []);
        event.target.value = "";
        const picked = addFiles(value.files, files, "picker", { max_files: 10 - value.retained.length });
        changeEdit({ files: picked.files });
        setError(picked.errors.join(" "));
      }} />
      <div className={actions}>
        <button type="button" className="ad-button-secondary" disabled={working} onClick={() => filePicker.current?.click()}>Attach files</button>
        {!detached && <button type="button" className="ad-button-primary" disabled={working || offline || !value.text.trim() && !value.retained.length && !value.files.length} onClick={() => void perform(async () => {
          await editQueuedPrompt(agentId, value.entry, value.text, value.retained.map(file => file.id), value.files, value.requestId);
          await finishEdit(value);
        })}>Save changes</button>}
        <button type="button" className="ad-button-secondary" disabled={working} onClick={() => void cancelEdit(value)}>Cancel edit</button>
      </div>
    </div>;
  }

  const card = phone ? "phone-card" : "transcript-held";
  const label = phone ? "phone-card-kicker" : "transcript-held-label";
  const actions = phone ? "phone-actions" : "transcript-held-actions";
  const row = (entry: ChatQueueEntry): ReactNode => {
    const pending = entry.delivery === "held";
    return <li className={card} key={entry.held_id}>
      {(!canCollapse || !pending || entry.manual_admission) &&
        <p className={label}>{!pending ? "Sending" : entry.manual_admission ? "Waiting to send" : "Queued"}</p>}
      {entry.text && <p className="chat-queue-text">{entry.text}</p>}
      <MessageAttachments agentId={agentId} attachments={entry.attachments} />
      {pending && <div className={actions}>
        <button type="button" className="ad-button-secondary" disabled={working || loadingEdit || !!edit} onClick={() => editRow(entry)}>Edit</button>
        <button type="button" className="ad-button-secondary" disabled={working || offline} onClick={() => void perform(async () => {
          const reply = await withdrawPrompt(agentId, entry.held_id, entry.revision);
          await storeWithdrawnDraft(agentId, reply);
        })}>Withdraw</button>
        {first === entry && !busy && !sendingRows.length && quotaBlocked && <button type="button" className="ad-button-primary" disabled={working || offline} onClick={() => void perform(async () => {
          const key = `${entry.held_id}:${entry.revision}`;
          const requestId = nowIds.current.get(key) ?? newRequestId();
          nowIds.current.set(key, requestId);
          const result = await sendQueueHead(agentId, entry, requestId);
          if (needsRecovery(interpretSubmissionReply(result))) throw new Error("Check recovery for this message’s delivery outcome.");
        })}>Send now</button>}
        {first === entry && busy && steerable && phone && <button type="button" className="ad-button-secondary" disabled={working || offline} onClick={() => void perform(async () => {
          const reply = interpretSubmissionReply(await steerPrompt(agentId, "", [], entry.request_id, entry.held_id, entry.revision));
          if (needsRecovery(reply)) throw new Error("Check recovery for this message’s delivery outcome.");
          if (reply.disposition === "held") throw new Error("This message was not steered. It is still queued.");
        })}>Steer</button>}
      </div>}
      {edit?.entry.held_id === entry.held_id && editor(edit, !pending)}
    </li>;
  };
  const more = pages.cursor;
  return <div className="chat-queue" ref={root} onFocusCapture={event => { focus.current = event.target; }}>
    {!!sendingRows.length && <ul className="chat-queue-list" aria-label="Sending messages">{sendingRows.map(row)}</ul>}
    {canCollapse && <button type="button" className="tool-toggle chat-queue-toggle" aria-expanded={expanded} aria-controls={listId} onClick={() => setExpanded(!expanded)}>
      <span aria-hidden="true">{expanded ? "▾ " : "▸ "}</span>Queued messages ({pendingRows.length})
    </button>}
    {!!pendingRows.length && <ol id={listId} className="chat-queue-list" hidden={!open} aria-label="Queued messages">{pendingRows.map(row)}</ol>}
    {edit && !attachedEdit && <div className={card}>{editor(edit, true)}</div>}
    {(storageError || error && (!edit || !open && attachedEdit)) &&
      <p className={phone ? "phone-error" : "transcript-held-error"} role="alert">{storageError || error}</p>}
    {shown.map(recovery => <RecoveryOffer key={recovery.request_id} agentId={agentId} recovery={recovery} phone={phone} offline={offline}
      onSettled={() => setPages(current => ({ ...current, older: current.older.filter(item => item.request_id !== recovery.request_id) }))} />)}
    {pages.error && <p className={phone ? "phone-error" : "transcript-held-error"} role="alert">{pages.error}</p>}
    {more && <button type="button" className="ad-button-secondary" disabled={working || offline || pages.loading}
      onClick={() => void loadOlder(more)}>Load more recovered messages</button>}
  </div>;
}
