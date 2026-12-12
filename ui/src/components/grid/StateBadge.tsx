import type { AgentStatus } from "../../api/types";
import { Badge } from "../ui";
import { statusLabel } from "../../lib/agentStatus";
export { stoppedOnError } from "../../lib/agentStatus";

export const restartHint = (agentInterface: string) =>
  agentInterface === "terminal" ? "Resume to restart it." : "Send a message or Resume to restart it.";

export function StateBadge({ state }: { state: AgentStatus }) {
  return (
    <Badge
      className={`state-badge ${state}`}
      variant={state === "done" ? "success" : state === "error" ? "danger" : state === "busy" ? "warning" : state === "waiting_input" ? "info" : "neutral"}
      state={state}
      indicator
      data-testid="state-badge"
    >
      {statusLabel(state)}
    </Badge>
  );
}
