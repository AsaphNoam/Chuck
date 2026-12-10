import { createContext, useContext, useState } from "react";
import { thoughtScope, useReasoningStore } from "../../../store/reasoningStore";
import { useThoughtScope } from "../TurnList";

// A consolidated thought/tool run owns the single disclosure (FS-03.R136).
export const InlineThinkingContext = createContext(false);

// One compact disclosure per live reasoning span (FS-03.R57, TS-08.R59). While
// its turn and child scope run it starts open, and a manual collapse holds for
// that span's later chunks only; other spans keep their own state (FS-03.R73).
// Completed activity starts closed. It is never persisted and reserves no space
// after reload.
export function ThinkingDisclosure({ text, activityId, spanKey }: { text: string; activityId?: string; spanKey?: string }) {
  const inline = useContext(InlineThinkingContext);
  const scope = useThoughtScope();
  const live = Boolean(scope?.live);
  const key = scope ? thoughtScope(scope.turnKey, activityId, spanKey) : "";
  const collapsed = useReasoningStore((state) => (scope ? state.byAgent[scope.agentId]?.collapsed.includes(key) : false));
  const setCollapsed = useReasoningStore((state) => state.setCollapsed);
  const [local, setLocal] = useState(false);
  const open = live ? !collapsed : local;
  const toggle = () => (live && scope ? setCollapsed(scope.agentId, key, open) : setLocal(!local));
  if (inline) return <p className="thinking-text">{text}</p>;
  return (
    <section className="thinking" data-ui="runtime-activity" data-slot="thinking">
      <button type="button" className="tool-toggle" aria-expanded={open} onClick={toggle}>
        {open ? "▾" : "▸"} Thinking
      </button>
      {open && <p className="thinking-text">{text}</p>}
    </section>
  );
}
