import { useEffect, useMemo } from "react";
import { useSearchParams } from "react-router-dom";
import { useQuery } from "@tanstack/react-query";
import { readFollowUp } from "../../api/followUps";
import type { TranscriptEvent } from "../../api/types";

/** Retained passage links work in both the active and archived readers. */
export function useFollowUpSource(events: TranscriptEvent[], ready: boolean) {
  const [params] = useSearchParams();
  const requested = params.has("followUpSeq");
  const seq = Number(params.get("followUpSeq"));
  const itemId = params.get("followUpItem");
  const sourceId = params.get("followUpSource");
  const item = useQuery({ queryKey: ["follow-up-source", itemId], queryFn: () => readFollowUp(itemId!), enabled: requested && Boolean(itemId) });
  const source = item.data?.sources?.find((entry) => entry.source_id === sourceId);
  const matched = Number.isSafeInteger(seq) && seq > 0 && events.some((event) => Number(event.seq) === seq);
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
  const notice = requested && ready && !matched ? <div role="status"><p>The saved passage could not be matched in this conversation.</p>{source?.excerpt && <blockquote>{source.excerpt}</blockquote>}{item.isError && <p>The saved evidence could not be loaded. Return to Follow-ups to read it.</p>}</div> : null;
  return { requested, reveal, notice };
}
