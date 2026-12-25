import { useQuery } from "@tanstack/react-query";
import { json } from "./http";
import type { QuestionAnswerMode, QuestionRequest, QuestionResolved } from "./types";

const path = (agentId: string) => `/api/sessions/${encodeURIComponent(agentId)}/question`;

export const questionActionsKey = (agentId: string) => ["question-actions", agentId] as const;

export function getQuestionActions(agentId: string, signal?: AbortSignal) {
  return json<{ pending_questions: QuestionRequest[] }>(path(agentId), { signal });
}

export function getQuestion(agentId: string, questionId: string, signal?: AbortSignal) {
  return json<{ question: QuestionRequest; resolution?: QuestionResolved }>(
    `${path(agentId)}?question_id=${encodeURIComponent(questionId)}`, { signal });
}

export function useQuestionActions(agentId: string, enabled: boolean) {
  return useQuery({
    queryKey: questionActionsKey(agentId),
    queryFn: ({ signal }) => getQuestionActions(agentId, signal),
    enabled,
  });
}

/** Answers or skips a pending question; 409 when no longer pending, 422
 * `invalid_answer` naming the field (TS-03.R97). */
export function answerQuestion(agentId: string, body: { question_id: string; action: "answer" | "skip"; answers?: Record<string, unknown>; answer_mode?: QuestionAnswerMode }) {
  return json<{ question_id: string; outcome: string }>(path(agentId), {
    method: "POST", headers: { "Content-Type": "application/json" }, body: JSON.stringify(body),
  });
}
