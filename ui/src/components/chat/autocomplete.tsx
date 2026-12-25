import { Fragment, useCallback, useEffect, useLayoutEffect, useRef, useState, type KeyboardEvent, type RefObject } from "react";
import { getAvailableCommands, searchSessionFiles } from "../../api/client";
import type { AvailableCommand } from "../../api/types";
import { makeFilePick, makePick, readableName, sharedFileInvocation, type InlinePick } from "./inlinePicks";

// The one keyboard-operated autocomplete picker for `@` files and `#` ACP
// commands, also available through `/` and `@` (FS-03.R30–R34).
// Both insert ordinary composer text — no structured
// attachment, no command persistence — so submission is unchanged. The agent
// composer and the Think Tank room composer share it; the room names which
// participant's workspace and session the suggestions come from (FS-21.R35).

type Trigger = { type: string; start: number; query: string };

const DESKTOP_PREFIXES = "@#/";

// A picker entry: `label` is shown, `insert` is the text that replaces the typed
// trigger token (already including its trailing space), and the optional
// description/hint annotate a command entry.
// A Think Tank room picker also offers participant mentions: `mention` marks
// such an item, and `group` labels the participant and file sections
// (FS-21.R46, TS-08.R97). `command` carries the advertised name of a command
// whose acceptance shows an inline name (FS-03.R121). `file` carries the
// absolute path of a shared-folder file shown by its name (FS-03.R123).
export type PickerItem = { label: string; insert: string; description?: string; hint?: string; group?: string; mention?: string; command?: string; file?: string };

/** A participant a room message may address. */
export type MentionTarget = { agentId: string; label: string; note?: string };

// detectTrigger finds the active `@`/`#`/`/` token ending at the cursor. A trigger is
// active only at a word boundary (start of input or after whitespace) with no
// whitespace between it and the cursor, so `user@example.com` never opens it.
function detectTrigger(text: string, cursor: number, prefixes = DESKTOP_PREFIXES): Trigger | null {
  for (let i = cursor - 1; i >= 0; i--) {
    const ch = text[i];
    if (ch === " " || ch === "\n" || ch === "\t") return null;
    if (prefixes.includes(ch)) {
      const before = i === 0 ? "" : text[i - 1];
      if (before === "" || before === " " || before === "\n" || before === "\t") {
        return { type: ch, start: i, query: text.slice(i + 1, cursor) };
      }
      if (ch !== "/") return null;
    }
  }
  return null;
}

// filterCommands keeps commands whose name or description contains the query
// (case-insensitive); an empty query keeps the whole advertised list (R33).
function filterCommands(commands: AvailableCommand[], query: string, inline = false, readable = false): PickerItem[] {
  const q = query.toLowerCase();
  return commands
    .filter((c) => q === "" || c.name.toLowerCase().includes(q) || c.description.toLowerCase().includes(q))
    .map((c) => ({
      // ACP advertises names without the invocation slash, so insert `/<name>`;
      // a Codex `$skill` therefore becomes `/$skill` (R33).
      // Agent chat composers show a readable name, not the identifier (FS-03.R122).
      label: readable ? readableName(c.name) : `/${c.name}`,
      insert: `/${c.name} `,
      description: c.description,
      hint: c.input_hint,
      ...(inline ? { command: c.name } : {}),
    }));
}

type CommandSnapshot = { commands: AvailableCommand[]; inline: boolean };

/** useAutocomplete owns trigger detection, suggestion fetching for one source
 *  agent, keyboard navigation and insertion. `qualify` may rewrite an inserted
 *  token, e.g. to name the participant whose workspace it came from. */
export function useAutocomplete({ sourceId, sourceKey = "", text, onText, onReplace, textareaRef, qualify, mentions, fileGroup, workspace, onMention, composer = false, prefixes = DESKTOP_PREFIXES, commandsOnly = false }: {
  sourceId: string;
  /** Live runtime identity; a change invalidates suggestions (TS-08.R176). */
  sourceKey?: string;
  /** Agent chat composers use the composer projection and inline names
   *  (FS-03.R121–R122, TS-03.R95); Think Tank rooms do not. */
  composer?: boolean;
  /** Trigger characters; the phone adds `$` (FS-20.R57). */
  prefixes?: string;
  /** Offer only commands, filtered in memory from one read per open token. */
  commandsOnly?: boolean;
  text: string;
  textareaRef: RefObject<HTMLTextAreaElement | null>;
  qualify?: (item: PickerItem) => string;
  /** Participants offered before files on `@`; selecting one reports its
   *  inserted UTF-16 range through onMention. */
  mentions?: MentionTarget[];
  fileGroup?: string;
  workspace?: { label: string; choices: readonly { id: string; label: string }[]; onChange: (id: string) => void };
  onMention?: (agentId: string, start: number, end: number) => void;
} & ({ onText: (next: string) => void; onReplace?: never } | { onReplace: (next: string, caret: number, pick?: InlinePick) => void; onText?: never })) {
  const [trigger, setTrigger] = useState<Trigger | null>(null);
  const [items, setItems] = useState<PickerItem[]>([]);
  const [highlight, setHighlight] = useState(0);
  const activeOption = useRef<HTMLLIElement>(null);
  const [loading, setLoading] = useState(false);
  const [lookupError, setLookupError] = useState("");
  // dismissedStart holds the offset of a trigger token dismissed with Escape, so
  // the picker stays closed for that token until a fresh trigger is typed (R32).
  const [dismissedStart, setDismissedStart] = useState<number | null>(null);
  const reqRef = useRef(0);
  const pendingCursor = useRef<number | null>(null);
  // One command read per open token when commandsOnly (TS-08.R176).
  const tokenRead = useRef<{ key: string; read: Promise<CommandSnapshot> } | null>(null);
  const readCommands = (): Promise<CommandSnapshot> =>
    getAvailableCommands(sourceId, composer ? "composer" : undefined)
      .then((res) => ({ commands: res.commands ?? [], inline: composer && res.inline_names === true }));

  const open = trigger !== null && trigger.start !== dismissedStart && (sourceId !== "" || !!workspace);
  const hasSuggestions = open && items.length > 0;

  const reset = useCallback(() => {
    reqRef.current++;
    pendingCursor.current = null;
    tokenRead.current = null;
    setLoading(false);
    setTrigger(null);
    setItems([]);
    setHighlight(0);
    setDismissedStart(null);
  }, []);

  // Fetch suggestions whenever the active trigger, its query or the source
  // changes. A per-request token discards stale answers (INV §1); any failure
  // clears items so the picker shows an empty state and never blocks typing.
  const roomPicker = !!workspace;
  useLayoutEffect(() => {
    if (!roomPicker) return;
    reqRef.current++;
    setItems([]);
    setHighlight(0);
    setLookupError("");
  }, [roomPicker, sourceId, sourceKey, open, trigger?.type, trigger?.start, trigger?.query]);

  useEffect(() => {
    const token = ++reqRef.current;
    if (!open || !trigger) {
      setItems([]);
      tokenRead.current = null;
      return;
    }
    setHighlight(0);
    setLookupError("");
    const failed = (label: string) => {
      if (workspace && token === reqRef.current) setLookupError((previous) => previous ? "Workspace lookup failed." : `${label} could not be loaded.`);
    };
    if (commandsOnly) {
      const key = `${sourceId}\u0000${sourceKey}\u0000${trigger.type}${trigger.start}`;
      if (tokenRead.current?.key !== key) {
        setItems([]);
        setLoading(true);
        tokenRead.current = { key, read: readCommands() };
      }
      tokenRead.current.read.then((res) => {
        if (token !== reqRef.current) return;
        setLoading(false);
        setItems(filterCommands(res.commands, trigger.query, res.inline, composer));
      }, () => {
        if (token !== reqRef.current) return;
        setLoading(false);
        setItems([]);
      });
    } else if (trigger.type === "@") {
      const q = trigger.query.toLowerCase();
      const people: PickerItem[] = (mentions ?? [])
        .filter((m) => m.label.toLowerCase().includes(q))
        .map((m) => ({ label: `@${m.label}`, insert: `@${m.label} `, description: m.note, group: "Participants", mention: m.agentId }));
      setItems(people);
      if (!sourceId) return;
      // Each source publishes as soon as it answers, so a slow or failed one
      // never hides the other (FS-03.R33).
      let fileItems: PickerItem[] = [];
      let sharedItems: PickerItem[] = [];
      let commandItems: PickerItem[] = [];
      const publish = () => {
        if (token === reqRef.current) setItems([...people, ...fileItems, ...sharedItems, ...commandItems]);
      };
      searchSessionFiles(sourceId, trigger.query).then((res) => {
        fileItems = res.files.map((f) => ({ label: f, insert: `@${f} `, group: fileGroup ?? "Files" }));
        // The project's shared folder follows the checkout files (FS-03.R123).
        sharedItems = res.shared_files.map((f) => ({ label: f.rel, insert: sharedFileInvocation(f.path), group: workspace ? `Shared files from ${workspace.label}` : "Shared files", file: f.path }));
        publish();
      }, () => failed("Files"));
      readCommands().then((res) => {
        commandItems = filterCommands(res.commands, trigger.query, res.inline, composer).map((item) => ({ ...item, group: workspace ? `Commands from ${workspace.label}` : "Commands" }));
        publish();
      }, () => failed("Commands"));
    } else if (sourceId) {
      readCommands()
        .then((res) => {
          if (token === reqRef.current) setItems(filterCommands(res.commands, trigger.query, res.inline, composer).map((item) => workspace ? { ...item, group: `Commands from ${workspace.label}` } : item));
        })
        .catch(() => {
          if (token === reqRef.current) setItems([]);
          failed("Commands");
        });
    }
    // eslint-disable-next-line react-hooks/exhaustive-deps
    return () => { reqRef.current++; };
  }, [sourceId, sourceKey, open, trigger?.type, trigger?.start, trigger?.query, mentions, fileGroup, composer, commandsOnly]);

  // Restore the caret after a programmatic insert (React resets it on value change).
  useLayoutEffect(() => {
    if (pendingCursor.current !== null && textareaRef.current) {
      const pos = pendingCursor.current;
      pendingCursor.current = null;
      textareaRef.current.setSelectionRange(pos, pos);
    }
  }, [text, textareaRef]);

  const syncTrigger = (el: HTMLTextAreaElement) => {
    const next = detectTrigger(el.value, el.selectionStart ?? el.value.length, prefixes);
    setTrigger(next);
    // Leaving the token (whitespace/caret move) clears an Escape dismissal so the
    // next trigger reopens the picker.
    if (!next) setDismissedStart(null);
  };

  const accept = (item: PickerItem) => {
    if (!trigger) return;
    const el = textareaRef.current;
    const cursor = el?.selectionStart ?? text.length;
    // Accept only while the textarea still holds the same token (TS-08.R177).
    const live = el ? detectTrigger(el.value, cursor, prefixes) : trigger;
    if (!live || live.start !== trigger.start || live.type !== trigger.type || live.query !== trigger.query) {
      setTrigger(live);
      return;
    }
    const inline = !onReplace ? undefined
      : item.command !== undefined ? makePick(trigger.start, item.command)
      : item.file !== undefined ? makeFilePick(trigger.start, item.file)
      : undefined;
    const insert = inline ? inline.visible : item.mention || !qualify ? item.insert : qualify(item);
    const next = text.slice(0, trigger.start) + insert + text.slice(cursor);
    const caret = trigger.start + insert.length;
    if (onReplace) onReplace(next, caret, inline?.pick);
    else {
      pendingCursor.current = caret;
      onText(next);
    }
    if (item.mention) onMention?.(item.mention, trigger.start, trigger.start + insert.trimEnd().length);
    setTrigger(null);
    setItems([]);
    setDismissedStart(null);
  };

  /** onKeyDown handles picker keys and reports whether it consumed the event. */
  const onKeyDown = (event: KeyboardEvent<HTMLTextAreaElement>): boolean => {
    if (event.nativeEvent.isComposing || (event.key === "Enter" && event.shiftKey)) return false;
    if (!open) return false;
    if (event.key === "Escape") {
      event.preventDefault();
      setDismissedStart(trigger?.start ?? null);
      return true;
    }
    if (!hasSuggestions) return false;
    if (event.key === "ArrowDown") {
      event.preventDefault();
      setHighlight((h) => (h + 1) % items.length);
      return true;
    }
    if (event.key === "ArrowUp") {
      event.preventDefault();
      setHighlight((h) => (h - 1 + items.length) % items.length);
      return true;
    }
    if (event.key === "Enter" || (event.key === "Tab" && !workspace)) {
      event.preventDefault();
      accept(items[highlight]);
      return true;
    }
    return false;
  };

  useLayoutEffect(() => {
    const row = activeOption.current;
    const list = row?.closest("ul");
    if (!row || !list) return;
    const bounds = row.getBoundingClientRect();
    const viewport = list.getBoundingClientRect();
    if (bounds.bottom > viewport.bottom) list.scrollTop += bounds.bottom - viewport.bottom;
    else if (bounds.top < viewport.top) list.scrollTop -= viewport.top - bounds.top;
  }, [highlight, items, open]);

  const withFiles = trigger?.type === "@" && !commandsOnly;
  const list = open ? (
    <ul className="composer-picker" role="listbox" aria-label={withFiles ? (mentions ? "Participants, files and commands" : "Files and commands") : "Commands"}>
      {items.length === 0 ? (
        <li className="composer-picker-empty" aria-disabled="true">
          {withFiles ? (mentions ? "No matching participants, files or commands" : "No matching files or commands")
            : commandsOnly && loading ? "Looking up commands…"
            : commandsOnly && trigger?.query ? "No matching commands" : "No commands available"}
        </li>
      ) : (
        items.map((item, i) => (
          <Fragment key={item.label + i}>
            {item.group && item.group !== items[i - 1]?.group && (
              <li className="composer-picker-group" role="presentation">{item.group}</li>
            )}
            <li
              ref={i === highlight ? activeOption : undefined}
              role="option"
              aria-selected={i === highlight}
              className={i === highlight ? "composer-picker-item is-active" : "composer-picker-item"}
              onMouseDown={(event) => { event.preventDefault(); accept(item); }}
            >
              <span className="composer-picker-label">{item.label}</span>
              {item.description && <span className="composer-picker-desc">{item.description}</span>}
              {item.hint && <span className="composer-picker-hint">{item.hint}</span>}
            </li>
          </Fragment>
        ))
      )}
    </ul>
  ) : null;

  const picker = open && workspace ? (
    <div className="think-tank-workspace-picker composer-picker">
      <label>
        Workspace
        <select value={sourceId} disabled={workspace.choices.length === 0}
          onChange={(event) => {
            workspace.onChange(event.target.value);
            textareaRef.current?.focus({ preventScroll: true });
          }}
          onKeyDown={(event) => {
            if (event.key !== "Escape") return;
            event.preventDefault();
            event.stopPropagation();
            setDismissedStart(trigger?.start ?? null);
            textareaRef.current?.focus({ preventScroll: true });
          }}>
          {!sourceId && <option value="">{workspace.choices.length ? "Choose workspace" : "No workspaces available"}</option>}
          {workspace.choices.map((choice) => <option key={choice.id} value={choice.id}>{choice.label}</option>)}
        </select>
      </label>
      {lookupError && <p role="status">{lookupError}</p>}
      {list}
    </div>
  ) : list;

  return { syncTrigger, onKeyDown, picker, reset, clearTrigger: () => setTrigger(null) };
}
