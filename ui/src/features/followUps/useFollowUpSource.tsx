import { useEffect, useMemo } from "react";
import { useSearchParams } from "react-router-dom";
import { useQuery } from "@tanstack/react-query";
import { matchFollowUpSource, readFollowUp } from "../../api/followUps";
import type { TranscriptEvent } from "../../api/types";

const fallbackText = {
  superseded: "Part of the saved passage was replaced by an Edit. The saved evidence is shown below.",
  missing: "The saved passage could not be matched in this conversation.",
} as const;

/**
 * Retained passage links work in both the active and archived readers. A
 * link reveals its event only when the server's shared source check finds the
 * whole saved range exact in active history; otherwise the saved evidence is
 * shown (FS-23.R4, TS-16.R3).
 */
export function useFollowUpSource(events: TranscriptEvent[], ready: boolean) {
  const [params] = useSearchParams();
  const requested = params.has("followUpSeq");
  const seq = Number(params.get("followUpSeq"));
  const itemId = params.get("followUpItem");
  const sourceId = params.get("followUpSource");
  const located = requested && Boolean(itemId) && Boolean(sourceId);
  const item = useQuery({ queryKey: ["follow-up-source", itemId], queryFn: () => readFollowUp(itemId!), enabled: located });
  const match = useQuery({ queryKey: ["follow-up-source-match", itemId, sourceId], queryFn: () => matchFollowUpSource(itemId!, sourceId!), enabled: located });
  const source = item.data?.sources?.find((entry) => entry.source_id === sourceId);
  const present = Number.isSafeInteger(seq) && seq > 0 && events.some((event) => Number(event.seq) === seq);
  const matched = present && source?.seq_from === seq && match.data?.state === "exact";
  const settled = !located || ((item.isSuccess || item.isError) && (match.isSuccess || match.isError));
  const reveal = useMemo(() => requested && matched ? { seq } : null, [requested, matched, seq]);
  useEffect(() => {
    if (!ready || !reveal) return;
    const frame = requestAnimationFrame(() => requestAnimationFrame(() => {
      const target = document.querySelector<HTMLElement>(`[data-seq="${seq}"]`);
      if (!target) return;
      for (const detail of Array.from(document.querySelectorAll("details"))) if (detail.contains(target)) detail.open = true;
      target.scrollIntoView({ block: "center" });
    }));
    return () => cancelAnimationFrame(frame);
  }, [ready, reveal, seq]);
  const message = match.data?.state === "superseded" ? fallbackText.superseded : fallbackText.missing;
  const notice = requested && ready && settled && !matched ? <div role="status"><p>{message}</p>{source?.excerpt && <blockquote>{source.excerpt}</blockquote>}{item.isError && <p>The saved evidence could not be loaded. Return to Follow-ups to read it.</p>}</div> : null;
  return { requested, reveal, notice };
}
