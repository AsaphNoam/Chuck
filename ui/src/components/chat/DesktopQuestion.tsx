import { createContext, useContext } from "react";
import { sseClient } from "../../api/sse";
import type { TranscriptEvent } from "../../api/types";
import { useTranscriptStore } from "../../store/transcriptStore";
import { useUiStore } from "../../store/uiStore";
import { QuestionCard } from "./renderers/QuestionCard";
import { useQuestionActions } from "./useQuestionActions";

export const RoomQuestionRefresh = createContext<(() => Promise<void>) | null>(null);
type QuestionProps = { agentId: string; event: TranscriptEvent };

/** The desktop side of the shared question card (TS-08.R190): liveness and the
 *  settled outcome live in the transcript store, and a lost race reads the
 *  transcript back through the stream client that owns snapshot reconciliation. */
export function DesktopQuestion(props: QuestionProps) {
  return props.event.delivery === "async" ? <AsyncDesktopQuestion {...props} /> : <BlockingDesktopQuestion {...props} />;
}

function BlockingDesktopQuestion({ agentId, event }: QuestionProps) {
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

function AsyncDesktopQuestion({ agentId, event }: QuestionProps) {
  const resolveQuestion = useTranscriptStore((state) => state.resolveQuestion);
  const offline = useUiStore((state) => state.connection !== "open");
  const actions = useQuestionActions(agentId, !event.resolved && !offline);
  const pending = actions.data?.pending_questions;
  const action = pending?.find((question) => question.question_id === event.question_id);
  const projection = { ...event, answer_mode: action?.answer_mode, claimed: action?.claimed };
  return (
    <QuestionCard agentId={agentId} event={projection} live={pending?.map((question) => question.question_id)}
      disabled={offline || actions.isError || actions.isFetching || !pending}
      onResolved={(questionId, outcome, answers) => resolveQuestion(agentId, questionId, outcome, answers)}
      onConflict={async () => {
        await sseClient.refreshTranscript(agentId);
        await actions.refetch({ throwOnError: true });
      }} />
  );
}
