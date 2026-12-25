import { useCallback, useEffect, useLayoutEffect, useRef, useState } from "react";
import { flushSync } from "react-dom";
import type { AgentState } from "../api/types";
import { getChatDraft, setChatDraft, subscribeChatDraft } from "../components/chat/drafts";
import { useAutocomplete } from "../components/chat/autocomplete";
import { expandPicks, type InlinePick } from "../components/chat/inlinePicks";
import { useInlinePicks } from "../components/chat/useInlinePicks";

/** Edits this phone's message draft for one agent (TS-08.R191): the text, its
 *  command suggestions and picked names, the caret and the software keyboard. The
 *  screen owns it, so a tab or sheet that takes the field away keeps the draft. */
export function usePhoneComposer(agentId: string, agent: AgentState | undefined, enabled: boolean) {
  const [text, setText] = useState(() => getChatDraft(agentId));
  // Command suggestions and inline picked names for the phone composer
  // (FS-20.R57–R58, TS-08.R176–R177/R180). Suggestions belong to this agent's
  // live runtime and stop while offline.
  const commandSource = enabled && agent?.running ? agentId : "";
  const composerRef = useRef<HTMLTextAreaElement | null>(null);
  const [inputVersion, setInputVersion] = useState(0);
  const composing = useRef(false);
  // The composition flag belongs to one textarea: a field replaced or unmounted
  // mid-composition (pane switch, Stop/Resume, Android remount) never delivers
  // its compositionend, so attaching or detaching a field clears it.
  const attachComposer = useCallback((el: HTMLTextAreaElement | null) => {
    composerRef.current = el;
    composing.current = false;
  }, []);
  const pendingCaret = useRef<number | null>(null);
  const inlinePicks = useInlinePicks();
  const writeDraft = (next: string, caret: number, added?: InlinePick, span?: { from: number; to: number }) => {
    const canonical = inlinePicks.edit(text, next, caret, added);
    setText(next);
    setChatDraft(agentId, canonical, next === canonical ? span : undefined);
  };
  const autocomplete = useAutocomplete({
    sourceId: commandSource,
    sourceKey: `${agent?.backend ?? ""}\u0000${agent?.session_id ?? ""}\u0000${agent?.started_at ?? ""}`,
    text,
    textareaRef: composerRef,
    composer: true,
    prefixes: "/#$@",
    commandsOnly: true,
    onReplace: (next, caret, pick) => {
      if (composing.current) return;
      pendingCaret.current = caret;
      if (pick && /Android/.test(navigator.userAgent)) {
        // Give the keyboard a fresh input connection with the new word boundary.
        // Commit and refocus within the acceptance gesture so typing can continue.
        flushSync(() => {
          setInputVersion((version) => version + 1);
          writeDraft(next, caret, pick);
        });
      } else {
        writeDraft(next, caret, pick);
      }
    },
  });
  const { reset: resetAutocomplete } = autocomplete;
  const { clear: clearPicks } = inlinePicks;
  // Any draft written outside this composer replaces its text as plain text.
  const replaceDraft = useCallback((next: string) => {
    clearPicks();
    resetAutocomplete();
    setText(next);
  }, [clearPicks, resetAutocomplete]);
  // After a typed edit, detect the token at the committed caret; after an
  // accepted suggestion, restore focus and the caret (TS-08.R177).
  const syncAfterEdit = useRef(false);
  useLayoutEffect(() => {
    const caret = pendingCaret.current;
    const el = composerRef.current;
    if (!el) return;
    if (caret !== null) {
      pendingCaret.current = null;
      el.setSelectionRange(caret, caret);
      el.focus({ preventScroll: true });
    } else if (syncAfterEdit.current && !composing.current) autocomplete.syncTrigger(el);
    syncAfterEdit.current = false;
  }, [text, inputVersion]); // eslint-disable-line react-hooks/exhaustive-deps
  // Size the suggestion list to the space above the field that remains
  // visible with the software keyboard open (TS-08.R177).
  const pickerOpen = autocomplete.picker !== null;
  useEffect(() => {
    const el = composerRef.current;
    const list = el?.closest(".phone-composer-field")?.querySelector<HTMLElement>(".composer-picker");
    if (!pickerOpen || !el || !list) return;
    const viewport = window.visualViewport;
    const fit = () => {
      const top = el.getBoundingClientRect().top - (viewport?.offsetTop ?? 0);
      list.style.maxHeight = `min(14rem, ${Math.max(88, Math.floor(top - 8))}px)`;
    };
    fit();
    viewport?.addEventListener("resize", fit);
    viewport?.addEventListener("scroll", fit);
    return () => {
      viewport?.removeEventListener("resize", fit);
      viewport?.removeEventListener("scroll", fit);
      list.style.maxHeight = "";
    };
  }, [pickerOpen]);
  const draftText = expandPicks(text, inlinePicks.picks);
  const syncCommandTrigger = (el: HTMLTextAreaElement) => { if (!composing.current) autocomplete.syncTrigger(el); };

  useEffect(() => { replaceDraft(getChatDraft(agentId)); }, [agentId]);
  useEffect(() => subscribeChatDraft(agentId, replaceDraft), [agentId, replaceDraft]);

  return {
    /** The field's text; `draftText` is what a send delivers, with picks expanded. */
    text, draftText, picks: inlinePicks, autocomplete, composerRef, attachComposer, inputVersion,
    composing, pendingCaret, syncAfterEdit, writeDraft, replaceDraft, syncCommandTrigger,
  };
}
