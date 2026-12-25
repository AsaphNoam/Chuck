import { useQuery } from "@tanstack/react-query";
import { getQuestionActions, questionActionsKey } from "../../api/questions";

export function useQuestionActions(agentId: string, enabled: boolean) {
  return useQuery({
    queryKey: questionActionsKey(agentId),
    queryFn: ({ signal }) => getQuestionActions(agentId, signal),
    enabled,
  });
}
