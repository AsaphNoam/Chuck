import { useId, useRef, useState } from "react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { getSessionModes, setSessionMode, type SessionModes } from "../../api/client";
import { VisuallyHidden } from "../ui";
import { ExpandIcon } from "../ui/icons";

// The live session's own permission modes as one choice (FS-03.R88). Only the
// provider's advertisement is offered, so the control is absent when there is
// none. A turn can move the mode itself (Claude leaving plan mode), so every
// agent state change rereads it; the previous answer stays visible meanwhile.
// People rarely change it, so the choices stay folded behind the current mode
// (FS-03.R140).
export function PermissionModeToggle({ agentId, agentState }: { agentId: string; agentState: string }) {
  const queryClient = useQueryClient();
  const queryKey = ["session-modes", agentId, agentState];
  const modes = useQuery({ queryKey, queryFn: () => getSessionModes(agentId), retry: false, placeholderData: (previous: SessionModes | undefined) => previous });
  const [error, setError] = useState<string | null>(null);
  const [open, setOpen] = useState(false);
  const choicesId = useId();
  const summary = useRef<HTMLButtonElement>(null);
  // A pointer pick folds the choices again. Arrow keys apply each mode they
  // pass, so a keyboard pick leaves them open.
  const byPointer = useRef(false);
  const fold = () => {
    setOpen(false);
    summary.current?.focus();
  };
  const change = useMutation({
    mutationFn: (mode: string) => setSessionMode(agentId, mode),
    onMutate: () => setError(null),
    onSuccess: (applied) => {
      queryClient.setQueryData(queryKey, { current: applied.current ?? "", options: applied.options ?? [] });
      if (byPointer.current) fold();
    },
    onError: (err) => {
      setError(err instanceof Error ? err.message : String(err));
      void queryClient.invalidateQueries({ queryKey: ["session-modes", agentId] });
    },
  });
  const options = modes.data?.options ?? [];
  if (options.length === 0) return null;
  const current = change.isPending ? change.variables : modes.data?.current;
  const currentName = options.find((option) => option.id === current)?.name ?? "Not reported";
  return (
    <div
      className="chat-permission-modes"
      onKeyDown={(event) => {
        byPointer.current = false;
        if (event.key !== "Escape" || !open) return;
        event.stopPropagation();
        fold();
      }}
    >
      <button ref={summary} type="button" className="chat-runtime-control" aria-expanded={open} aria-controls={open ? choicesId : undefined} aria-label={`Permissions: ${currentName}`} onClick={() => setOpen(!open)}>
        <span className="chat-runtime-control-label">Permissions</span>
        {!open && <span className="chat-runtime-control-value">{currentName}</span>}
        <ExpandIcon />
      </button>
      {open && (
        <fieldset id={choicesId} disabled={change.isPending} onPointerDown={() => { byPointer.current = true; }}>
          <legend><VisuallyHidden>Permissions</VisuallyHidden></legend>
          <div className="chat-permission-mode-options">
            {options.map((option) => (
              <label key={option.id} className="chat-permission-mode" title={option.description || undefined}>
                <input type="radio" name={`permission-mode-${agentId}`} value={option.id} checked={option.id === current} onChange={() => change.mutate(option.id)} />
                {option.name}
              </label>
            ))}
          </div>
        </fieldset>
      )}
      {error && <p className="form-error" role="alert">{error}</p>}
    </div>
  );
}
