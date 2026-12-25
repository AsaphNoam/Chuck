import { create } from "zustand";
import type { NotificationPayload } from "../api/types";
import { notificationAgentId } from "../lib/agentConversation";

export interface ToastItem {
  id: string;
  title: string;
  body?: string;
  // "notice" is client-side, success-adjacent feedback from a mutation response
  // (e.g. a recreated worktree checkout, FS-19.R7).
  type: NotificationPayload["notification_type"] | "error" | "notice";
  // The agent whose conversation the toast opens; absent on error toasts.
  agentId?: string;
  questionId?: string;
  /** Lifetime before it fades out; the default is 6s. */
  durationMs?: number;
}

/** Send/Steer outcome notices are brief confirmations, not standing state (FS-03.R50). */
export const OUTCOME_TOAST_MS = 3_000;
export const NORMAL_TOAST_MS = 6_000;
export const QUESTION_TOAST_MS = 3 * NORMAL_TOAST_MS;

const ATTENTION_TOASTS = new Set<ToastItem["type"]>(["waiting_input", "permission_required", "question_required"]);
/** Toasts that name why an agent waits; each replaces its waiting_input toast. */
const GATE_TOASTS = new Set<ToastItem["type"]>(["permission_required", "question_required"]);
const questionToastID = (agentId: string, questionId: string) => `${agentId}:question:${questionId}`;
const seenQuestionToasts = new Set<string>();

export function noticeQuestionOnce(agentId: string, questionId: string) {
  const id = questionToastID(agentId, questionId);
  if (seenQuestionToasts.has(id)) return false;
  seenQuestionToasts.add(id);
  if (seenQuestionToasts.size > 512) seenQuestionToasts.delete(seenQuestionToasts.values().next().value!);
  return true;
}

interface UiStoreState {
  density: { perRow: number; gap: number };
  groupLayout: Record<string, { collapsed: boolean }>;
  /** Per-project collapse overrides; a missing entry falls back to groupLayout (FS-02.R82). */
  projectGroupLayout: Record<string, Record<string, { collapsed: boolean }>>;
  connection: "connecting" | "open" | "reconnecting" | "down";
  contextMenu: { agentId: string; x: number; y: number; opener?: HTMLElement } | null;
  toasts: ToastItem[];
  setDensity: (density: { perRow: number; gap: number }) => void;
  setGroupLayout: (groups: Record<string, { collapsed: boolean }>, projectGroups?: Record<string, Record<string, { collapsed: boolean }>>) => void;
  /** Toggles one project's choice, or the shared choice where no project scopes the grid. */
  toggleGroupCollapsed: (group: string, project?: string) => void;
  setConnection: (connection: UiStoreState["connection"]) => void;
  openContextMenu: (agentId: string, x: number, y: number, opener?: HTMLElement) => void;
  closeContextMenu: () => void;
  pushToast: (notification: NotificationPayload) => void;
  /** Drops an agent's waiting/permission toasts once it no longer waits. */
  dismissAttention: (agentId: string) => void;
  dismissQuestion: (agentId: string, questionId: string) => void;
  pushError: (title: string, body?: string) => void;
  pushNotice: (title: string, body?: string, agentId?: string, durationMs?: number, id?: string) => void;
  dismissToast: (id: string) => void;
}

/** A project's own choice wins; otherwise the legacy shared choice applies (FS-02.R82). */
export function groupCollapsed(state: Pick<UiStoreState, "groupLayout" | "projectGroupLayout">, group: string, project?: string): boolean {
  return (project ? state.projectGroupLayout[project]?.[group]?.collapsed : undefined) ?? state.groupLayout[group]?.collapsed ?? false;
}

export const useUiStore = create<UiStoreState>((set) => ({
  density: { perRow: 3, gap: 16 },
  groupLayout: {},
  projectGroupLayout: {},
  connection: "connecting",
  contextMenu: null,
  toasts: [],
  setDensity: (density) => set({ density }),
  setGroupLayout: (groupLayout, projectGroupLayout = {}) => set({ groupLayout, projectGroupLayout }),
  toggleGroupCollapsed: (group, project) =>
    set((state) => {
      const collapsed = !groupCollapsed(state, group, project);
      if (!project) return { groupLayout: { ...state.groupLayout, [group]: { collapsed } } };
      return {
        projectGroupLayout: {
          ...state.projectGroupLayout,
          [project]: { ...state.projectGroupLayout[project], [group]: { collapsed } },
        },
      };
    }),
  setConnection: (connection) => set({ connection }),
  openContextMenu: (agentId, x, y, opener) => set({ contextMenu: { agentId, x, y, opener } }),
  closeContextMenu: () => set({ contextMenu: null }),
  pushToast: (notification) =>
    set((state) => {
      const agentId = notificationAgentId(notification);
      const type = notification.notification_type;
      const questionId = type === "question_required" ? notification.question_id : undefined;
      const id = agentId && questionId ? questionToastID(agentId, questionId) : `${notification.agent_id}-${type}-${notification.ts}`;
      if (questionId && state.toasts.some((toast) => toast.id === id)) return {};
      // A permission request or question also moves its agent into
      // waiting_input; the person sees one toast for it, the one naming why.
      if (type === "waiting_input" && agentId && state.toasts.some((toast) => toast.agentId === agentId && GATE_TOASTS.has(toast.type))) return {};
      return {
        toasts: [
          ...state.toasts.filter((toast) => toast.id !== id && !(GATE_TOASTS.has(type) && toast.agentId === agentId && toast.type === "waiting_input")),
          { id, title: notification.title, body: notification.body, type, agentId, questionId,
            durationMs: type === "question_required" ? QUESTION_TOAST_MS : undefined },
        ].slice(-4),
      };
    }),
  dismissAttention: (agentId) =>
    set((state) => {
      const toasts = state.toasts.filter((toast) => !(toast.agentId === agentId && !toast.questionId && ATTENTION_TOASTS.has(toast.type)));
      return toasts.length === state.toasts.length ? {} : { toasts };
    }),
  dismissQuestion: (agentId, questionId) => set((state) => {
    const toasts = state.toasts.filter((toast) => toast.id !== questionToastID(agentId, questionId));
    return toasts.length === state.toasts.length ? {} : { toasts };
  }),
  pushError: (title, body) =>
    set((state) => {
      const toast: ToastItem = {
        id: `error-${Date.now()}-${Math.random().toString(36).slice(2, 8)}`,
        title,
        body,
        type: "error",
      };
      return { toasts: [...state.toasts, toast].slice(-4) };
    }),
  pushNotice: (title, body, agentId, durationMs, id) =>
    set((state) => {
      const toast: ToastItem = {
        id: id ?? `notice-${Date.now()}-${Math.random().toString(36).slice(2, 8)}`,
        title,
        body,
        type: "notice",
        agentId,
        durationMs,
      };
      return { toasts: [...state.toasts, toast].slice(-4) };
    }),
  dismissToast: (id) => set((state) => ({ toasts: state.toasts.filter((toast) => toast.id !== id) })),
}));
