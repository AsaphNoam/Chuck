import { useMemo, useRef, useState, type KeyboardEvent } from "react";
import { AutoGrowTextarea } from "../../components/ui/AutoGrowTextarea";
import { newRequestId, useFollowUpMutations, useFollowUpPages, type FollowUp, type FollowUpError, type FollowUpSource } from "../../api/followUps";
import { FollowUpRevisitDialog } from "./FollowUpRevisitDialog";
import { getFileContent } from "../../api/client";
import { useAgentStore } from "../../store/agentStore";
import { FuIcon } from "./FollowUpIcon";

// FS-23.R1/R3/R5/R6: one list surface for the chat's Follow-ups tab and the
// project modal. Both read the same project query, so their counts agree.

export type FollowUpOrigin = { agent_id: string; name: string };

const generating = (item: FollowUp) => item.generation.state === "pending" || item.generation.state === "running";
const failed = (item: FollowUp) => item.generation.state === "failed" || item.generation.state === "interrupted";

export function sourceLocation(source: FollowUpSource) {
  if (source.path) {
    const lines = source.line_from ? `:${source.line_from}${source.line_to && source.line_to !== source.line_from ? `–${source.line_to}` : ""}` : "";
    return `${source.path}${lines}`;
  }
  if (source.seq_from) return source.seq_to && source.seq_to !== source.seq_from ? `events ${source.seq_from}–${source.seq_to}` : `event ${source.seq_from}`;
  return source.kind;
}

/**
 * Where a source opens from outside its chat: the chat, with a file source's
 * range in its reader. Opening a chat never resumes its agent (FS-23.R4).
 */
export function sourceConversationPath(item: FollowUp, source: FollowUpSource) {
  const agentId = source.agent_id || item.origin_agent_id;
  const params = new URLSearchParams();
  if (source.seq_from && !source.path) {
    params.set("followUpSeq", String(source.seq_from));
    params.set("followUpItem", item.item_id);
    params.set("followUpSource", source.source_id);
  }
  if (source.path) {
    params.set("file", source.path);
    if (source.line_from) params.set("fileLine", String(source.line_from));
  }
  const query = params.toString();
  const catalog = useAgentStore.getState();
  const archived = catalog.agents[agentId]?.archived || (catalog.hydrated && !catalog.agents[agentId]);
  return `/${archived ? "archive" : "agent"}/${encodeURIComponent(agentId)}${query ? `?${query}` : ""}`;
}

/** A saved line is a hint; only navigate to an excerpt that still matches. */
export function matchingSourceLine(content: string, source: FollowUpSource): number | undefined {
  if (!source.excerpt) return undefined;
  if (source.line_from) {
    const hintedRange = content.split("\n").slice(source.line_from - 1, source.line_to || source.line_from).join("\n");
    const offset = hintedRange.indexOf(source.excerpt);
    if (offset >= 0 && hintedRange.indexOf(source.excerpt, offset + 1) < 0) {
      return source.line_from + hintedRange.slice(0, offset).split("\n").length - 1;
    }
  }
  const index = content.indexOf(source.excerpt);
  if (index < 0 || content.indexOf(source.excerpt, index + 1) >= 0) return undefined;
  return content.slice(0, index).split("\n").length;
}

/** A submit shortcut matching the annotation tray: Ctrl/Cmd+Enter. */
const submitOnShortcut = (submit: () => void) => (event: KeyboardEvent<HTMLTextAreaElement>) => {
  if (event.key === "Enter" && (event.metaKey || event.ctrlKey)) {
    event.preventDefault();
    submit();
  }
};

export function FollowUpsPanel({ project, origin, origins, variant, onOpenSource }: {
  /** A project slug, or a retained collection's scope (collectionScope). */
  project: string;
  /** The chat this tab belongs to: lists its items and captures from it. */
  origin?: FollowUpOrigin;
  /** Project view: the chats items may come from, for grouping and capture. */
  origins?: FollowUpOrigin[];
  variant: "tab" | "project";
  onOpenSource?: (item: FollowUp, source: FollowUpSource) => void;
}) {
  const query = useFollowUpPages(project, origin?.agent_id);
  const firstPage = query.data?.pages[0];
  const items = useMemo(() => (query.data?.pages.flatMap((page) => page.items) ?? []).filter((item) => !origin || item.origin_agent_id === origin.agent_id), [query.data, origin]);
  const open = items.filter((item) => item.status === "open");
  const resolved = items.filter((item) => item.status === "resolved");
  const [selected, setSelected] = useState<string[]>([]);
  const [revisit, setRevisit] = useState<FollowUp[] | null>(null);
  const [newForms, setNewForms] = useState<string[]>([]);
  const openNewForm = (key: string) => setNewForms((current) => current.includes(key) ? current : [...current, key]);
  const closeNewForm = (key: string) => setNewForms((current) => current.filter((value) => value !== key));
  const chosen = open.filter((item) => selected.includes(item.item_id));
  const toggle = (id: string) => setSelected((ids) => ids.includes(id) ? ids.filter((x) => x !== id) : [...ids, id]);

  // The project view groups by originating chat, including stopped and
  // archived ones known only from their items.
  const groups = useMemo(() => {
    if (variant !== "project") return [{ origin: origin ?? null, items: open }];
    const names = new Map((origins ?? []).map((o) => [o.agent_id, o.name]));
    for (const item of items) if (!names.has(item.origin_agent_id)) names.set(item.origin_agent_id, item.origin_name || item.origin_agent_id);
    return [...names.entries()].map(([agent_id, name]) => ({ origin: { agent_id, name }, items: open.filter((item) => item.origin_agent_id === agent_id) }));
  }, [variant, origin, origins, items, open]);

  return (
    <section className="follow-ups" data-ui="follow-ups" data-variant={variant} aria-label="Follow-ups">
      <div className="follow-ups-toolbar">
        <div className="follow-ups-toolbar-primary">
          <span className="follow-ups-count" aria-live="polite"><strong>{origin ? (firstPage?.open_counts[origin.agent_id] ?? open.length) : (firstPage?.open_total ?? open.length)}</strong> open</span>
          <button type="button" className="ad-button-primary" disabled={chosen.length === 0} onClick={() => setRevisit(chosen)}>
            Revisit{chosen.length ? ` (${chosen.length})` : ""}
          </button>
        </div>
        {(origin || (variant === "project" && (origins?.length ?? 0) > 0)) && <button type="button" className="ad-button-secondary follow-ups-new" disabled={newForms.includes("general")} onClick={() => openNewForm("general")}><span aria-hidden="true">＋</span> New follow-up</button>}
      </div>
      {newForms.includes("general") && <NewFollowUp project={project} origin={origin} origins={origins} onClose={() => closeNewForm("general")} />}
      {query.isError && <p className="follow-ups-error" role="alert">Chuck could not load follow-ups. {(query.error as Error).message}</p>}
      {query.isLoading && <p className="follow-ups-empty">Loading follow-ups…</p>}
      {groups.map((group) => (
        <div key={group.origin?.agent_id ?? "chat"} className="follow-ups-group" data-slot="list">
          {variant === "project" && group.origin && <div className="follow-ups-group-header"><div className="follow-ups-group-identity"><h3 className="follow-ups-group-title">{group.origin.name}</h3><span className="follow-ups-group-count">{group.items.length} open</span></div><button type="button" className="ad-button-secondary follow-ups-new" disabled={newForms.includes(group.origin.agent_id)} onClick={() => openNewForm(group.origin!.agent_id)}><span aria-hidden="true">＋</span> New follow-up</button></div>}
          {variant === "project" && group.origin && newForms.includes(group.origin.agent_id) && <NewFollowUp project={project} origin={group.origin} onClose={() => closeNewForm(group.origin!.agent_id)} />}
          {group.items.length === 0 && !query.isLoading && <p className="follow-ups-empty">No open follow-ups.</p>}
          <ul className="follow-ups-items">
            {group.items.map((item) => (
              <FollowUpCard key={item.item_id} project={project} item={item} selected={selected.includes(item.item_id)}
                onToggle={() => toggle(item.item_id)} onOpenSource={onOpenSource} />
            ))}
          </ul>
        </div>
      ))}
      {resolved.length > 0 && (
        <details className="follow-ups-history">
          <summary>Resolved ({resolved.length})</summary>
          <ul className="follow-ups-items">
            {resolved.map((item) => <FollowUpCard key={item.item_id} project={project} item={item} onOpenSource={onOpenSource} />)}
          </ul>
        </details>
      )}
      {query.hasNextPage && <button type="button" className="ad-button-secondary" disabled={query.isFetchingNextPage} onClick={() => void query.fetchNextPage()}>
        {query.isFetchingNextPage ? "Loading…" : "Load more follow-ups"}
      </button>}
      {revisit && (
        <FollowUpRevisitDialog project={project} items={revisit} onClose={(sent) => {
          if (sent) setSelected([]);
          setRevisit(null);
        }} />
      )}
    </section>
  );
}

function FollowUpCard({ project, item, selected, onToggle, onOpenSource }: {
  project: string;
  item: FollowUp;
  selected?: boolean;
  onToggle?: () => void;
  onOpenSource?: (item: FollowUp, source: FollowUpSource) => void;
}) {
  const { update } = useFollowUpMutations(project);
  const [editing, setEditing] = useState<{ title: string; description: string; base: number; requestId: string } | null>(null);
  const [error, setError] = useState("");
  const [sourceError, setSourceError] = useState<{ source: FollowUpSource; message: string } | null>(null);
  const openSource = async (source: FollowUpSource) => {
    setSourceError(null);
    if (!source.path) { onOpenSource?.(item, source); return; }
    try {
      const file = await getFileContent(source.agent_id || item.origin_agent_id, source.path);
      const line = matchingSourceLine(file.content, source);
      if (line === undefined) {
        setSourceError({ source, message: "The saved excerpt no longer has a unique match in this file. The saved evidence is shown below." });
        return;
      }
      onOpenSource?.(item, { ...source, line_from: line, line_to: line + source.excerpt.split("\n").length - 1 });
    } catch {
      setSourceError({ source, message: "The source file could not be read. The saved evidence is shown below." });
    }
  };
  const requestIds = useRef<Record<string, string>>({});
  // One request id per intended change, kept across retries of that change.
  const requestFor = (key: string) => (requestIds.current[key] ??= newRequestId());
  const settle = (key: string) => { delete requestIds.current[key]; };

  const change = (key: string, body: { status?: "open" | "resolved"; retry?: boolean }) => {
    setError("");
    update.mutate({ itemId: item.item_id, body: { request_id: requestFor(key), expected_revision: item.revision, ...body } }, {
      onSuccess: () => settle(key),
      onError: (err) => {
        const e = err as FollowUpError;
        if (e.details?.code === "revision_conflict") settle(key);
        setError(e.message);
      },
    });
  };
  const save = () => {
    if (!editing) return;
    setError("");
    update.mutate({ itemId: item.item_id, body: { request_id: editing.requestId, expected_revision: editing.base, title: editing.title, description: editing.description } }, {
      onSuccess: () => setEditing(null),
      onError: (err) => {
        const e = err as FollowUpError;
        const current = e.details?.current;
        if (current) {
          // Never overwrite silently: keep the draft, rebase on what changed.
          setEditing({ ...editing, base: current.revision, requestId: newRequestId() });
          setError(`Changed since you opened it. Current title: “${current.title || "(none yet)"}”. Save again to replace it.`);
        } else {
          setError(e.message);
        }
      },
    });
  };
  const state = item.status === "resolved" ? "resolved" : generating(item) ? "generating" : failed(item) ? "failed" : undefined;
  const capture = [item.capture_selection, item.capture_instruction, item.capture_input].filter(Boolean);
  return (
    <li className="follow-up" data-slot="item" data-state={state} data-selected={selected || undefined}>
      <div className="follow-up-head">
        {onToggle && (
          <input type="checkbox" className="follow-up-select" checked={Boolean(selected)} onChange={onToggle}
            aria-label={`Select ${item.title || "follow-up"} for revisit`} />
        )}
        <div className="follow-up-text">
          {editing ? (
            <form className="follow-up-edit" onSubmit={(event) => { event.preventDefault(); save(); }}>
              <label>Title<input value={editing.title} maxLength={200} autoFocus onChange={(event) => setEditing({ ...editing, title: event.target.value })} /></label>
              <label>Description<AutoGrowTextarea value={editing.description} rows={4} onKeyDown={submitOnShortcut(save)}
                onChange={(event) => setEditing({ ...editing, description: event.target.value })} /></label>
              <div className="follow-up-actions">
                <button type="submit" className="ad-button-primary" disabled={update.isPending}>Save</button>
                <button type="button" className="ad-button-secondary" onClick={() => { setEditing(null); setError(""); }}>Cancel</button>
              </div>
            </form>
          ) : (
            <>
              <div className="follow-up-heading">
                <strong className="follow-up-title">{item.title || (generating(item) ? "Formulating…" : "Untitled follow-up")}</strong>
                <div className="follow-up-actions follow-up-card-actions">
                  <button type="button" className="ad-button-secondary" onClick={() => setEditing({ title: item.title, description: item.description, base: item.revision, requestId: newRequestId() })}>Edit</button>
                  {failed(item) && item.status === "open" && <button type="button" className="ad-button-secondary" onClick={() => change("retry", { retry: true })}>Retry</button>}
                  {item.status === "open"
                    ? <button type="button" className="ad-button-secondary" onClick={() => change("resolve", { status: "resolved" })}>Resolve</button>
                    : <button type="button" className="ad-button-secondary" onClick={() => change("reopen", { status: "open" })}>Reopen</button>}
                </div>
              </div>
              {item.description && <p className="follow-up-description">{item.description}</p>}
              {generating(item) && <p className="follow-up-status" role="status">Formulating from {item.origin_name || "the chat"}’s context. You can edit it now.</p>}
              {failed(item) && (
                <p className="follow-up-status" role="alert">
                  {item.generation.error || "Formulation failed."} The capture is saved.
                </p>
              )}
            </>
          )}
        </div>
      </div>
      {capture.length > 0 && (
        <details className="follow-up-capture" open={!item.title && !editing}>
          <summary>Original capture</summary>
          {item.capture_selection && <blockquote>{item.capture_selection}</blockquote>}
          {item.capture_instruction && <p>Annotation: {item.capture_instruction}</p>}
          {item.capture_input && <p>Note: {item.capture_input}</p>}
        </details>
      )}
      {(item.sources?.length ?? 0) > 0 && (
        <ul className="follow-up-sources" data-slot="sources" aria-label="Sources">
          {item.sources!.map((source) => (
            <li key={source.source_id}>
              <button type="button" className="ad-button-ghost" onClick={() => void openSource(source)} disabled={!onOpenSource}
                aria-label={`${source.label || source.kind} · ${sourceLocation(source)}`}
                title={source.excerpt}><FuIcon name={source.path ? "file" : "events"} size={13} />{sourceLocation(source)}</button>
            </li>
          ))}
        </ul>
      )}
      {sourceError && <div className="follow-up-source-error" role="status"><p>{sourceError.message}</p><blockquote>{sourceError.source.excerpt}</blockquote>
        <button type="button" className="ad-button-secondary" onClick={() => onOpenSource?.(item, { ...sourceError.source, line_from: undefined, line_to: undefined })}>Open current file without saved location</button>
      </div>}
      {error && <p className="follow-up-error" role="alert">{error}</p>}
    </li>
  );
}

/** A rough thought without a source. The origin is explicit, never guessed. */
function NewFollowUp({ project, origin, origins, onClose }: { project: string; origin?: FollowUpOrigin; origins?: FollowUpOrigin[]; onClose: () => void }) {
  const { create } = useFollowUpMutations(project);
  const [text, setText] = useState("");
  const [chosen, setChosen] = useState("");
  const [error, setError] = useState("");
  const requestId = useRef("");
  const originId = origin?.agent_id ?? chosen;
  const submit = () => {
    if (!text.trim() || !originId) return;
    requestId.current ||= newRequestId();
    setError("");
    create.mutate({ request_id: requestId.current, origin_agent_id: originId, input: text }, {
      onSuccess: () => { requestId.current = ""; setText(""); onClose(); },
      // The thought and request id stay, so Save retries the same capture.
      onError: (err) => setError((err as Error).message),
    });
  };
  return (
    <form className="follow-up-new" data-slot="capture" onSubmit={(event) => { event.preventDefault(); submit(); }}>
      {!origin && (
        <label>Originating chat
          <select value={chosen} onChange={(event) => setChosen(event.target.value)} required>
            <option value="">Choose a chat…</option>
            {(origins ?? []).map((o) => <option key={o.agent_id} value={o.agent_id}>{o.name}</option>)}
          </select>
        </label>
      )}
      <div className="follow-up-new-heading"><strong>New follow-up</strong><span>{origin?.name || "Choose an originating chat"}</span></div>
      <label>Thought<AutoGrowTextarea value={text} rows={3} autoFocus onChange={(event) => setText(event.target.value)} onKeyDown={submitOnShortcut(submit)}
        placeholder="What should you come back to?" /></label>
      {error && <p className="follow-up-error" role="alert">{error}</p>}
      <div className="follow-up-actions">
        <button type="submit" className="ad-button-primary" disabled={!text.trim() || !originId || create.isPending}>Create follow-up</button>
        <button type="button" className="ad-button-secondary" onClick={onClose}>Cancel</button>
      </div>
    </form>
  );
}
