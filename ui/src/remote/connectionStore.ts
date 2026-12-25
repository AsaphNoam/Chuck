import { create } from "zustand";
import type { AgentState } from "../api/types";

export type PhoneLink = "checking" | "connected" | "reconnecting" | "unreachable" | "unpaired";

interface ConnectionState {
  link: PhoneLink;
  /** When the Mac stopped answering; set while unreachable (FS-20.R23). */
  unreachableSince: number | null;
  /** Bumped on every event that can change Home, for debounced refetches. */
  revision: number;
  /** Every agent, hydrated from the stream's state_update snapshot. */
  agents: Record<string, AgentState>;
  /** Per-agent counter bumped when its transcript grows. */
  transcriptRev: Record<string, number>;
  /** Bumped when an edit revises an agent's history; its reader refetches from the start (FS-01.R61). */
  revisionEpoch: Record<string, number>;
  heldRev: Record<string, number>;
  setLink: (link: PhoneLink) => void;
  bump: () => void;
}

export const useConnection = create<ConnectionState>((set) => ({
  link: "checking",
  unreachableSince: null,
  revision: 0,
  agents: {},
  transcriptRev: {},
  revisionEpoch: {},
  heldRev: {},
  setLink: (link) =>
    set((state) => ({
      link,
      unreachableSince:
        link === "unreachable" ? (state.unreachableSince ?? Date.now()) : link === "connected" ? null : state.unreachableSince,
    })),
  bump: () => set((state) => ({ revision: state.revision + 1 })),
}));
