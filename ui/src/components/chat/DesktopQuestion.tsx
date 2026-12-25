import { createContext, useContext } from "react";
import { sseClient } from "../../api/sse";
import type { TranscriptEvent } from "../../api/types";
import { useTranscriptStore } from "../../store/transcriptStore";
import { QuestionCard } from "./renderers/QuestionCard";

export const RoomQuestionRefresh = createContext<(() => Promise<void>) | null>(null);

/** The desktop side of the shared question card (TS-08.R190): liveness and the
 *  settled outcome live in the transcript store, and a lost race reads the
 *  transcript back through the stream client that owns snapshot reconciliation. */
export function DesktopQuestion({ agentId, event }: { agentId: string; event: TranscriptEvent }) {
  const refreshRoom = useContext(RoomQuestionRefresh);
  const live = useTranscriptStore((state) => state.liveQuestions[agentId]);
  const resolveQuestion = useTranscriptStore((state) => state.resolveQuestion);
  return (
    <QuestionCard agentId={agentId} event={event} live={refreshRoom ? undefined : live} disabled={false}
      onResolved={(questionId, outcome, answers) => {
        if (!refreshRoom) resolveQuestion(agentId, questionId, outcome, answers);
      }}
      onConflict={refreshRoom ?? (() => sseClient.refreshTranscript(agentId))} />
  );
}
