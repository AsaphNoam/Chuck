import { json } from "./http";

/** Answers or skips a pending question; 409 when no longer pending, 422
 * `invalid_answer` naming the field (TS-03.R97). */
export function answerQuestion(agentId: string, body: { question_id: string; action: "answer" | "skip"; answers?: Record<string, unknown> }) {
  return json<{ question_id: string; outcome: string }>(`/api/sessions/${encodeURIComponent(agentId)}/question`, {
    method: "POST", headers: { "Content-Type": "application/json" }, body: JSON.stringify(body),
  });
}
