import { useEffect, useRef } from "react";
import { useQuery } from "@tanstack/react-query";
import { getQuestion } from "../../api/questions";
import type { QuestionRequest, TranscriptEvent } from "../../api/types";
import { QuestionCard } from "./renderers/QuestionCard";

export function QuestionLinks({ questions, open }: {
  questions: QuestionRequest[] | undefined;
  open: (id: string) => void;
}) {
  const list = useRef<HTMLDetailsElement>(null);
  if (!questions?.length) return null;
  return (
    <details ref={list} className="question-links">
      <summary className="ad-button-secondary">Questions ({questions.length})</summary>
      <ul aria-label="Open questions">
        {questions.map((question) => (
          <li key={question.question_id}>
            <button type="button" className="ad-button-secondary" onClick={() => {
              if (list.current) list.current.open = false;
              open(question.question_id);
            }}>
              {question.fields.find((field) => !field.note_for)?.title || question.message || "Question"}
            </button>
          </li>
        ))}
      </ul>
    </details>
  );
}

/** A targeted card uses a loaded outcome when available and the exact
 * question route when its outcome or actions are outside the window. */
export function QuestionTarget({ agentId, questionId, offline, phone = false, recorded }: {
  agentId: string;
  questionId: string;
  offline: boolean;
  phone?: boolean;
  recorded?: TranscriptEvent;
}) {
  const target = useQuery({
    queryKey: ["question-target", agentId, questionId],
    queryFn: ({ signal }) => getQuestion(agentId, questionId, signal),
    enabled: !offline && !recorded,
    retry: false,
  });
  const focus = useRef<HTMLElement>(null);
  useEffect(() => {
    const element = focus.current;
    element?.scrollIntoView?.({ block: "nearest" });
    element?.focus({ preventScroll: true });
  }, [agentId, questionId]);
  const { question, resolution } = target.data ?? {};
  const event = recorded ?? (question && { kind: "question_request", ...question, resolved: resolution?.outcome, answers: resolution?.answers });
  return (
    <section ref={focus} tabIndex={-1} aria-label="Selected question" className={phone ? "phone-card phone-question" : "question-target"}>
      {event ? (
        <QuestionCard agentId={agentId} event={event as TranscriptEvent} live={resolution ? [] : [questionId]} disabled={offline || target.isFetching || target.isError}
          onResolved={() => { void target.refetch(); }} onConflict={async () => { await target.refetch({ throwOnError: true }); }} />
      ) : <p role="status">{offline ? "Reconnect to open this question." : target.isError
        ? (target.error as Error & { status?: number }).status === 404 ? "This question is no longer available." : "Could not load this question."
        : "Loading question…"}</p>}
    </section>
  );
}
