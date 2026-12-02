import { useUiStore } from "../../store/uiStore";

// A healthy link needs no indicator; only connecting, reconnecting or down shows (FS-12.R6).
export function ConnectionDot() {
  const connection = useUiStore((state) => state.connection);
  if (connection === "open") return null;
  return (
    <span className="connection-status" data-ui="connection-indicator" data-state={connection} aria-label={`SSE ${connection}`}>
      <span className={`connection-dot ${connection}`} data-slot="indicator" />
      <span data-slot="label">{connection}</span>
    </span>
  );
}
