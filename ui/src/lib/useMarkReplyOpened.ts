import { useEffect } from "react";
import type { AgentState } from "../api/types";

/**
 * Reports the newest reply as opened while its chat is on a visible page
 * (FS-02.R92). The server clears the marker on every device, so nothing is
 * stored here; a failed report is retried when the page is next shown.
 */
export function useMarkReplyOpened(agent: Pick<AgentState, "agent_id" | "new_reply_at"> | undefined) {
  const id = agent?.agent_id;
  const repliedAt = agent?.new_reply_at;
  useEffect(() => {
    if (!id || !repliedAt) return;
    const report = () => {
      if (document.visibilityState !== "visible") return;
      void fetch(`/api/sessions/${encodeURIComponent(id)}/opened`, {
        method: "POST",
        credentials: "same-origin",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ replied_at: repliedAt }),
      }).catch(() => undefined);
    };
    report();
    document.addEventListener("visibilitychange", report);
    return () => document.removeEventListener("visibilitychange", report);
  }, [id, repliedAt]);
}
