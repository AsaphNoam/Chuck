import { useEffect, useMemo, useRef, useState, type KeyboardEvent } from "react";
import { AutoGrowTextarea } from "../../components/ui/AutoGrowTextarea";
import { Link } from "react-router-dom";
import { isCollectionScope, matchFollowUpSource, newRequestId, readFollowUp, useFollowUpMutations, useFollowUpPages, type FollowUp, type FollowUpError, type FollowUpRevisit, type FollowUpSource } from "../../api/followUps";
import { agentConversationPath } from "../../lib/agentConversation";
import { FollowUpRevisitDialog } from "./FollowUpRevisitDialog";
import { getFileContent } from "../../api/client";
import { useAgentStore } from "../../store/agentStore";
import { agentStatus } from "../../lib/agentStatus";
import { FuIcon } from "./FollowUpIcon";

// FS-23.R1/R3/R5/R6: one list surface for the chat's Follow-ups tab and the
// project modal. Both read the same project query, so their counts agree.

export type FollowUpOrigin = { agent_id: string; name: string };

/** Project-wide items have no origin; the empty id keys their group and count. */
const PROJECT_ORIGIN: FollowUpOrigin = { agent_id: "", name: "Project" };
/** The toolbar's New follow-up form, which chooses its attribution. */
const GENERAL_FORM = "general";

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

function OriginStatus({ id }: { id: string }) {
  const agent = useAgentStore((state) => state.agents[id]);
  if (!agent) return null;
  const { state, label } = agentStatus(agent);
  const status = agent.archived ? "archived" : state;
  const text = agent.archived ? "Archived" : state === "waiting_input" ? "Waiting input" : state === "busy" ? "Running" : label;
  return <span className={`follow-up-origin-status ${status}`}><i aria-hidden="true" />{text}</span>;
}

export function FollowUpsPanel({ project, origin, origins, variant, onOpenSource }: {
  /** A project slug, or a retained collection's scope (collectionScope). */
  project: string;
  /** The chat this tab belongs to: lists its items and captures from it. */
  origin?: FollowUpOrigin;
  /** Project view: the running chats a new follow-up may be attributed to.
   * The server's roster of this project incarnation's chats narrows them. */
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
  const [delivery, setDelivery] = useState<FollowUpRevisit>();
  const deliveredAgentName = useAgentStore((state) => state.agents[delivery?.target_agent_id ?? ""]?.name);
  // Drafts are owned here, keyed by form, not by the list projection: a
  // group's draft outlives the group's last open item (FS-23.R3).
  const [newForms, setNewForms] = useState<Record<string, FollowUpOrigin | null>>({});
  const openNewForm = (key: string, preset: FollowUpOrigin | null) => setNewForms((current) => key in current ? current : { ...current, [key]: preset });
  const closeNewForm = (key: string) => setNewForms((current) => {
    const next = { ...current };
    delete next[key];
    return next;
  });
  // A same-slug chat retained from a replaced project definition is not in
  // this incarnation's roster, so it is never offered (TS-16.R1/R9).
  const roster = firstPage?.origin_agents;
  const eligible = useMemo(() => roster ? (origins ?? []).filter((o) => roster.includes(o.agent_id)) : origins ?? [], [origins, roster]);
  const unlisted = roster ? (origins ?? []).filter((o) => !roster.includes(o.agent_id)).map((o) => o.agent_id).sort().join(",") : "";
  const checkedUnlisted = useRef("");
  const refetch = query.refetch;
  useEffect(() => {
    // A chat launched after the roster was read is checked once against a fresh one.
    if (!unlisted || unlisted === checkedUnlisted.current) return;
    checkedUnlisted.current = unlisted;
    void refetch();
  }, [unlisted, refetch]);
  const chosen = open.filter((item) => selected.includes(item.item_id));
  const toggle = (id: string) => setSelected((ids) => ids.includes(id) ? ids.filter((x) => x !== id) : [...ids, id]);

  // The project view lists existing items grouped by originating chat,
  // including stopped and archived ones, with project-wide items first. A
  // chat with no open items has no group (FS-23.R1).
  const groups = useMemo(() => {
    if (variant !== "project") return [{ origin: origin ?? null, items: open }];
    const byOrigin = new Map<string, { origin: FollowUpOrigin; items: FollowUp[] }>();
    for (const item of open) {
      const id = item.origin_agent_id;
      const group = byOrigin.get(id) ?? { origin: id ? { agent_id: id, name: item.origin_name || id } : PROJECT_ORIGIN, items: [] };
      group.items.push(item);
      byOrigin.set(id, group);
    }
    for (const [key, preset] of Object.entries(newForms)) {
      if (key !== GENERAL_FORM && preset && !byOrigin.has(key)) byOrigin.set(key, { origin: preset, items: [] });
    }
    return [...byOrigin.values()].sort((a, b) => a.origin.agent_id === "" ? -1 : b.origin.agent_id === "" ? 1 : a.origin.name.localeCompare(b.origin.name));
  }, [variant, origin, open, newForms]);
  // A retained collection has no active project to attribute new items to.
  const canCreate = Boolean(origin) || (variant === "project" && !isCollectionScope(project));
  const attributable = (id: string) => id === "" || eligible.some((o) => o.agent_id === id);

  return (
    <section className="follow-ups" data-ui="follow-ups" data-variant={variant} aria-label="Follow-ups">
      <div className="follow-ups-toolbar">
        <div className="follow-ups-toolbar-primary">
          <span className="follow-ups-count" aria-live="polite"><strong>{origin ? (firstPage?.open_counts[origin.agent_id] ?? open.length) : (firstPage?.open_total ?? open.length)}</strong> open</span>
          <button type="button" className="ad-button-primary" disabled={chosen.length === 0} onClick={() => { setDelivery(undefined); setRevisit(chosen); }}>
            Revisit ({chosen.length})
          </button>
          {chosen.length > 0 && <button type="button" className="ad-button-secondary" onClick={() => setSelected([])}>Clear</button>}
        </div>
        {canCreate && <button type="button" className="ad-button-secondary follow-ups-new" disabled={GENERAL_FORM in newForms} onClick={() => openNewForm(GENERAL_FORM, null)}><FuIcon name="plus" size={14} /> New follow-up</button>}
      </div>
      {delivery?.target_agent_id && (
        <p className="follow-up-revisit-hint" role="status">
          Revisit delivered to <Link to={agentConversationPath(delivery.target_agent_id)}>{deliveredAgentName || delivery.target_name || "the recipient"}</Link>.
        </p>
      )}
      {GENERAL_FORM in newForms && <NewFollowUp project={project} origin={origin} origins={eligible} onClose={() => closeNewForm(GENERAL_FORM)} />}
      {query.isError && <p className="follow-ups-error" role="alert">Chuck could not load follow-ups. {(query.error as Error).message}</p>}
      {query.isLoading && <p className="follow-ups-empty">Loading follow-ups…</p>}
      {variant === "project" && !query.isLoading && !query.isError && items.length === 0 && <p className="follow-ups-empty">No follow-ups in this project yet.</p>}
      {groups.map((group) => (
        <div key={group.origin?.agent_id ?? "chat"} className="follow-ups-group" data-slot="list">
          {variant === "project" && group.origin && (
            <div className="follow-ups-group-header">
              <div className="follow-ups-group-identity">
                <h3 className="follow-ups-group-title">{group.origin.name}</h3>
                {group.origin.agent_id && <OriginStatus id={group.origin.agent_id} />}
                <span className="follow-ups-group-count">{firstPage?.open_counts[group.origin.agent_id] ?? group.items.length} open</span>
              </div>
              {canCreate && attributable(group.origin.agent_id) && <button type="button" className="ad-button-secondary follow-ups-new" disabled={group.origin.agent_id in newForms}
                onClick={() => openNewForm(group.origin!.agent_id, group.origin)}><FuIcon name="plus" size={13} />New follow-up</button>}
            </div>
          )}
          {variant === "project" && group.origin && group.origin.agent_id in newForms
            && <NewFollowUp project={project} preset={group.origin} origins={eligible} onClose={() => closeNewForm(group.origin!.agent_id)} />}
          {variant !== "project" && group.items.length === 0 && !query.isLoading && <p className="follow-ups-empty">No open follow-ups.</p>}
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
          <summary><FuIcon name="chevron" size={14} />Resolved ({resolved.length})</summary>
          <ul className="follow-ups-items">
            {resolved.map((item) => <FollowUpCard key={item.item_id} project={project} item={item} onOpenSource={onOpenSource} />)}
          </ul>
        </details>
      )}
      {query.hasNextPage && <button type="button" className="ad-button-secondary" disabled={query.isFetchingNextPage} onClick={() => void query.fetchNextPage()}>
        {query.isFetchingNextPage ? "Loading…" : "Load more follow-ups"}
      </button>}
      {revisit && (
        <FollowUpRevisitDialog project={project} items={revisit} onClose={(sent, receipt) => {
          if (sent) {
            setSelected([]);
            setDelivery(receipt);
          }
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
  // A list entry carries only the first sources; Show all reads the item's
  // exact evidence (TS-16.R4, FS-23.R6, ARCH-POST028-17).
  const [allSources, setAllSources] = useState<{ revision: number; sources: FollowUpSource[] } | null>(null);
  const [loadingSources, setLoadingSources] = useState(false);
  const shownSources = allSources?.revision === item.revision ? allSources.sources : item.sources ?? [];
  const hiddenSources = Math.max(0, (item.source_count ?? 0) - shownSources.length);
  const showAllSources = async () => {
    setLoadingSources(true);
    setError("");
    try {
      const full = await readFollowUp(item.item_id);
      setAllSources({ revision: full.revision, sources: full.sources ?? [] });
    } catch {
      setError("The remaining sources could not be loaded. Try again.");
    } finally {
      setLoadingSources(false);
    }
  };
  const openSource = async (listed: FollowUpSource) => {
    setSourceError(null);
    const path = listed.path;
    if (!path) { onOpenSource?.(item, listed); return; }
    let source = listed;
    try {
      // A list entry carries a shortened excerpt; matching and the shown
      // evidence use the item's exact source (TS-16.R4, ARCH-POST028-17).
      if (listed.excerpt_truncated) source = (await readFollowUp(item.item_id)).sources?.find((entry) => entry.source_id === listed.source_id) ?? listed;
      // The saved path must still name the same qualified file (TS-16.R3).
      const identity = await matchFollowUpSource(item.item_id, source.source_id);
      if (identity.state === "moved" || identity.state === "missing") {
        setSourceError({ source, message: "The saved path no longer names the file this evidence came from. The saved evidence is shown below." });
        return;
      }
      const file = await getFileContent(source.agent_id || item.origin_agent_id, path);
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
                <strong className="follow-up-title">{generating(item) && <i aria-hidden="true" />}{item.title || (generating(item) ? "Formulating…" : "Untitled follow-up")}</strong>
                <div className="follow-up-actions follow-up-card-actions">
                  <button type="button" className="ad-button-secondary" onClick={() => setEditing({ title: item.title, description: item.description, base: item.revision, requestId: newRequestId() })}>Edit</button>
                  {failed(item) && item.status === "open" && <button type="button" className="ad-button-secondary" onClick={() => change("retry", { retry: true })}><FuIcon name="retry" size={13} />Retry</button>}
                  {item.status === "open"
                    ? <button type="button" className="ad-button-secondary" onClick={() => change("resolve", { status: "resolved" })}>Resolve</button>
                    : <button type="button" className="ad-button-secondary" onClick={() => change("reopen", { status: "open" })}>Reopen</button>}
                </div>
              </div>
              {item.description && <p className="follow-up-description">{item.description}</p>}
              {generating(item) && <p className="follow-up-status" role="status">Formulating from {item.origin_name || "the chat"}’s context. You can edit it now.</p>}
              {failed(item) && (
                <p className="follow-up-status" role="alert">
                  <FuIcon name="error" size={15} /><span>{item.generation.error || "Formulation failed."} <strong>The capture is saved.</strong></span>
                </p>
              )}
            </>
          )}
        </div>
      </div>
      {capture.length > 0 && (
        <details className="follow-up-capture" open={!item.title && !editing}>
          <summary><FuIcon name="chevron" size={14} />Original capture{!item.title && <small>Expanded until titled</small>}</summary>
          {item.capture_selection && <blockquote>{item.capture_selection}</blockquote>}
          {item.capture_instruction && <p><strong>Annotation:</strong> {item.capture_instruction}</p>}
          {item.capture_input && <p><strong>Note:</strong> {item.capture_input}</p>}
        </details>
      )}
      {shownSources.length > 0 && (
        <ul className="follow-up-sources" data-slot="sources" aria-label="Sources">
          {shownSources.map((source) => (
            <li key={source.source_id}>
              <button type="button" className="ad-button-ghost" onClick={() => void openSource(source)} disabled={!onOpenSource}
                aria-label={`${source.label || source.kind} · ${sourceLocation(source)}`}
                title={source.excerpt}><FuIcon name={source.path ? "file" : "events"} size={13} /><span>{sourceLocation(source)}</span></button>
            </li>
          ))}
          {hiddenSources > 0 && <li><button type="button" className="ad-button-ghost follow-up-sources-more" onClick={() => void showAllSources()} disabled={loadingSources}>
            {loadingSources ? "Loading sources…" : `Show all ${item.source_count} sources`}</button></li>}
        </ul>
      )}
      {sourceError && <div className="follow-up-source-error" role="status"><p>{sourceError.message}</p><blockquote>{sourceError.source.excerpt}</blockquote>
        <button type="button" className="ad-button-secondary" onClick={() => onOpenSource?.(item, { ...sourceError.source, line_from: undefined, line_to: undefined })}>Open current file without saved location</button>
      </div>}
      {error && <p className="follow-up-error" role="alert">{error}</p>}
    </li>
  );
}

/**
 * A rough thought without a source, attributed explicitly — never guessed — to
 * a running chat or to the entire project. A project item has no chat to
 * formulate from, so the operator writes its title (FS-23.R2). In the project
 * view (no fixed origin) a chosen or group chat that stops running, or leaves
 * the roster, blocks saving until the operator chooses again; the text stays.
 */
function NewFollowUp({ project, origin, preset, origins, onClose }: {
  project: string;
  /** The chat tab's own chat: always the origin. */
  origin?: FollowUpOrigin;
  /** A project group's origin, kept while it remains eligible. */
  preset?: FollowUpOrigin;
  origins?: FollowUpOrigin[];
  onClose: () => void;
}) {
  const { create } = useFollowUpMutations(project);
  const [text, setText] = useState("");
  const [title, setTitle] = useState("");
  const [chosen, setChosen] = useState<string | null>(origin?.agent_id ?? preset?.agent_id ?? null);
  const [error, setError] = useState("");
  const requestId = useRef("");
  const projectView = !origin;
  const projectWide = chosen === "";
  const stale = projectView && Boolean(chosen) && !(origins ?? []).some((o) => o.agent_id === chosen);
  const staleName = useAgentStore((state) => (chosen && state.agents[chosen]?.name) || undefined) ?? (preset?.agent_id === chosen ? preset?.name : chosen);
  const picking = projectView && (!preset || chosen !== preset.agent_id || stale);
  const ready = chosen !== null && !stale && (projectWide ? Boolean(title.trim()) : Boolean(text.trim()));
  const submit = () => {
    if (!ready || chosen === null) return;
    requestId.current ||= newRequestId();
    setError("");
    const body = projectWide
      ? { request_id: requestId.current, project, title, ...(text.trim() ? { description: text } : {}) }
      : { request_id: requestId.current, origin_agent_id: chosen, input: text, ...(projectView ? { project } : {}) };
    create.mutate(body, {
      onSuccess: () => { requestId.current = ""; setText(""); setTitle(""); onClose(); },
      // The input and request id stay, so Save retries the same capture.
      onError: (err) => setError((err as Error).message),
    });
  };
  const choose = (value: string) => { requestId.current = ""; setChosen(value === "none" ? null : value); };
  const heading = origin ? origin.name : chosen === null ? "Choose who it belongs to" : projectWide ? "Entire project"
    : stale ? staleName : origins?.find((o) => o.agent_id === chosen)?.name;
  return (
    <form className="follow-up-new" data-slot="capture" onSubmit={(event) => { event.preventDefault(); submit(); }}>
      {picking && (
        <label>Attribute to
          <select value={chosen ?? "none"} onChange={(event) => choose(event.target.value)} required autoFocus>
            <option value="none" disabled>Choose an agent or the project…</option>
            <option value="">Entire project</option>
            {stale && <option value={chosen!} disabled>{staleName} (not available)</option>}
            {(origins ?? []).map((o) => <option key={o.agent_id} value={o.agent_id}>{o.name}</option>)}
          </select>
        </label>
      )}
      {stale && <p className="follow-up-error" role="alert">{staleName} can no longer take new follow-ups here. Choose a running chat or Entire project; your text is kept.</p>}
      <div className="follow-up-new-heading"><strong>New follow-up</strong><span>{heading}</span></div>
      {projectWide ? (
        <>
          <label>Title<input value={title} autoFocus={!picking} onChange={(event) => setTitle(event.target.value)} placeholder="What should the project come back to?" /></label>
          <label>Description<AutoGrowTextarea value={text} rows={3} onChange={(event) => setText(event.target.value)} onKeyDown={submitOnShortcut(submit)}
            placeholder="Optional details" /></label>
        </>
      ) : (
        <label>Thought<AutoGrowTextarea value={text} rows={3} autoFocus={!picking} onChange={(event) => setText(event.target.value)} onKeyDown={submitOnShortcut(submit)}
          placeholder="What should you come back to?" /></label>
      )}
      {error && <p className="follow-up-error" role="alert">{error}</p>}
      <div className="follow-up-actions">
        <button type="submit" className="ad-button-primary" disabled={!ready || create.isPending}>Create follow-up</button>
        <button type="button" className="ad-button-secondary" onClick={onClose}>Cancel</button>
      </div>
    </form>
  );
}
