import type { BackendType } from "../schemas/backends";

// BACKEND_TYPE_LABELS is the single display-name mapping for the backend type
// union, replacing the per-component inlined ternaries (three-way drift risk).
export const BACKEND_TYPE_LABELS: Record<BackendType, string> = {
  "claude-acp": "Claude",
  "codex-acp": "Codex / OpenAI",
  "opencode-acp": "OpenCode",
  "openhands-acp": "OpenHands",
  "antigravity-acp": "Antigravity",
};

// SEEDED_BACKEND_TYPE_OPTIONS are the types a fresh home seeds, in order.
// Onboarding edits a seeded entry, so it offers only these.
export const SEEDED_BACKEND_TYPE_OPTIONS = ["claude-acp", "codex-acp", "opencode-acp", "openhands-acp"] as const;
export type SeededBackendType = (typeof SEEDED_BACKEND_TYPE_OPTIONS)[number];

// BACKEND_TYPE_OPTIONS is the ordered list for <select> options. Antigravity
// is opt-in: it is created from Settings and never seeded (FS-09.R87).
export const BACKEND_TYPE_OPTIONS: BackendType[] = [...SEEDED_BACKEND_TYPE_OPTIONS, "antigravity-acp"];
