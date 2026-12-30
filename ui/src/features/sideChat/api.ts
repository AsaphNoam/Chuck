import { json } from "../../api/http";
import type { AgentState, AnnotationBatch } from "../../api/types";

export interface SideChatLink {
  child_agent_id: string;
  parent_agent_id: string;
  project: string;
  route: "native_fork" | "transcript";
  active: boolean;
  follow_enabled: boolean;
  link_version: number;
  parent_revision: number;
  covered_seq: number;
  follow_state?: "following" | "off" | "revision_changed" | "continuity_changed" | "unavailable";
  reason?: string;
  continuity_changed?: boolean;
  continuity_reason?: string;
  context_pending?: boolean;
  context?: { observed_at?: string; examined_seq: number; gap_from?: number; gap_through?: number };
  newer_activity?: boolean;
  pending_status_request_id?: string;
}

export interface SideChatContext extends SideChatLink {
  status?: SideChatStatus;
}

export interface SideChatDirectoryEntry extends SideChatLink {
  agent?: Pick<AgentState, "agent_id" | "name" | "archived">;
  status?: Pick<AgentState, "state" | "detail">;
}

export interface SideChatStatus {
  phase: string;
  request_id?: string;
  answer_seq?: number;
  evidence_at?: string;
  answered_at?: string;
  reason?: string;
}

export type StartRoute = SideChatLink["route"];
type Route = { available: boolean; reason?: string };
export interface StartPlan {
  parent_agent_id: string;
  plan_id: string;
  native_plan_id?: string;
  project: string;
  group: string;
  cwd: string;
  backend: string;
  model: string;
  effort?: string;
  skip_permissions?: boolean;
  native: Route;
  transcript: Route;
}

export interface CreationCommand {
  command_id: string;
  plan_id: string;
  route: StartRoute;
  message?: string;
  start_with_status?: boolean;
  annotation?: Omit<AnnotationBatch, "target" | "command_id">;
}

export interface Creation {
  command_id: string;
  child_agent_id: string;
  phase: "allocating" | "published" | "refused" | "uncertain" | "dismissed";
  reason?: string;
  input_pending?: boolean;
  link?: SideChatDirectoryEntry;
}

const session = (id: string) => `/api/sessions/${encodeURIComponent(id)}`;
const childrenPath = (id: string) => `${session(id)}/side-chats`;
const commandPath = (id: string, command: string) => `${childrenPath(id)}/commands/${encodeURIComponent(command)}`;
const post = <T>(path: string, body: unknown) => json<T>(path, {
  method: "POST",
  headers: { "Content-Type": "application/json" },
  body: JSON.stringify(body),
});

export const readPreflight = (id: string) => json<StartPlan>(`${childrenPath(id)}/preflight`);
export const readChildren = (id: string, after = "", signal?: AbortSignal) =>
  json<{ children: SideChatDirectoryEntry[]; next_after?: string }>(`${childrenPath(id)}?after=${encodeURIComponent(after)}`, { signal });
export const createSideChat = (id: string, command: CreationCommand) => post<Creation>(childrenPath(id), command);
export const readCreation = (id: string, command: string) => json<Creation>(commandPath(id, command));
export const dismissCreation = (id: string, command: string) => post<Creation>(`${commandPath(id, command)}/dismiss`, {});
export const readSideChat = (id: string, signal?: AbortSignal) => json<SideChatContext>(`${session(id)}/side-chat`, { signal });
export function changeSideChat<T = SideChatLink>(link: SideChatLink, action: string, commandId: string, fields = {}) {
  return post<T>(`${session(link.child_agent_id)}/side-chat/${action}`, {
    command_id: commandId,
    link_version: link.link_version,
    ...fields,
  });
}
