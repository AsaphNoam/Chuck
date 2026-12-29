import { useState } from "react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { getSessionModes, setSessionMode, type SessionModes } from "../../api/client";
import { RuntimeSlider } from "./RuntimeSlider";

// The live session's own permission modes as one choice (FS-03.R88/R140). Only the
// provider's advertisement is offered, so the control is absent when there is
// none. A turn can move the mode itself (Claude leaving plan mode), so every
// agent state change rereads it; the previous answer stays visible meanwhile.
export function PermissionModeToggle({ agentId, generation, agentState, open, onOpenChange }: { agentId: string; generation: string | undefined; agentState: string; open: boolean; onOpenChange: (open: boolean) => void }) {
  const queryClient = useQueryClient();
  const sessionModes = { queryKey: ["session-modes", agentId, generation] };
  const modes = useQuery({
    queryKey: [...sessionModes.queryKey, agentState],
    queryFn: () => getSessionModes(agentId),
    staleTime: 0,
    retry: false,
    placeholderData: (previous: SessionModes | undefined) => previous,
  });
  const [error, setError] = useState<string | null>(null);
  const change = useMutation({
    mutationFn: (mode: string) => setSessionMode(agentId, mode),
    onMutate: () => setError(null),
    onSuccess: async (applied) => {
      // The state may have changed during the POST. Retire older reads for
      // this session and publish the confirmation to each of its cached states.
      await queryClient.cancelQueries(sessionModes);
      queryClient.setQueriesData(sessionModes, { current: applied.current ?? "", options: applied.options ?? [] });
    },
    onError: (err) => {
      setError(err instanceof Error ? err.message : String(err));
      void queryClient.invalidateQueries(sessionModes);
    },
  });
  const options = modes.data?.options ?? [];
  if (options.length === 0) return null;
  const current = change.isPending ? change.variables : modes.data?.current;
  // Disabling a pending group would drop keyboard focus to the page, so the
  // slider stays focusable and ignores input until the change settles.
  return (
    <>
      <RuntimeSlider
        label="Permissions"
        value={current ?? ""}
        options={options}
        open={open}
        onOpenChange={onOpenChange}
        onSelect={(mode) => change.mutate(mode)}
        busy={change.isPending}
      />
      {error && <p className="form-error" role="alert">{error}</p>}
    </>
  );
}
