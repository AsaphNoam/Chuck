import { QUERY_KEYS, queryClient } from "./config";
import { REMOTE_QUERY_KEY } from "./remote";
import { PIPELINE_QUERY_KEYS } from "./pipelines";
import { TASK_QUERY_KEYS } from "./tasks";
import { SCHEDULE_QUERY_KEYS } from "./schedules";
import { THINK_TANK_KEYS, noteThinkTankActivity } from "./thinkTanks";
import { thinkTankUpdateSchema } from "../schemas/thinkTank";
import type { Config } from "../schemas/config";
import { notificationMuteKey, type BusEvent, type NotificationPayload } from "./types";
import { pipelineUpdateSchema, type PipelineRunDetail } from "../schemas/pipeline";
import { useAnnotationStore } from "../store/annotationStore";
import { noticeQuestionOnce, useUiStore } from "../store/uiStore";
import { ownerKey } from "../features/fileTabs/model";
import { fileTabs } from "../features/fileTabs/store";
import { listDrafts, purgeOwnerDrafts, restoreDrafts } from "../features/fileTabs/drafts";
import { notificationAgentId, openAgentConversation } from "../lib/agentConversation";
import { pipelineAttentionText } from "../features/pipelines/pipelineLabels";

// Task events are refetch signals. Invalidate tasks before the dependent run details (TS-03.R28).
export function onTaskUpdate() {
  onTaskCapacityUpdate();
  queryClient.invalidateQueries({ queryKey: PIPELINE_QUERY_KEYS.runDetails });
}

export function onTaskCapacityUpdate() {
  queryClient.invalidateQueries({ queryKey: TASK_QUERY_KEYS.all });
}

export function onPipelineProposalUpdate() {
  queryClient.invalidateQueries({ queryKey: PIPELINE_QUERY_KEYS.proposals });
}

// Schedule and remote state are read back over REST (TS-10.R60, TS-13.R3).
export function onScheduleUpdate() {
  queryClient.invalidateQueries({ queryKey: SCHEDULE_QUERY_KEYS.all });
}

export function onRemoteUpdate() {
  queryClient.invalidateQueries({ queryKey: REMOTE_QUERY_KEY });
}

export function onPipelineUpdate(event: MessageEvent<string>) {
  const envelope = JSON.parse(event.data) as BusEvent<unknown>;
  const update = pipelineUpdateSchema.parse(envelope.data);
  const key = PIPELINE_QUERY_KEYS.run(update.run_id);
  const cached = queryClient.getQueryData<PipelineRunDetail>(key);
  const attentionChanged = cached?.run.revision === update.revision
    && cached.run.attention_reason !== undefined
    && cached.run.attention_reason !== update.attention_reason;
  if (!cached || cached.run.revision < update.revision || attentionChanged) {
    queryClient.invalidateQueries({ queryKey: key });
  }
  queryClient.invalidateQueries({ queryKey: PIPELINE_QUERY_KEYS.runs });
  // Workspace state (removal, dirty/unknown) changes without a run revision,
  // so every pipeline update refetches the open workspace views (TS-09.R65).
  queryClient.invalidateQueries({ queryKey: PIPELINE_QUERY_KEYS.workspaces });
}

// Room events announce committed state. Refresh the list and judge results before applying the room update.
export function onThinkTankUpdate(event: MessageEvent<string>) {
  const parsed = thinkTankUpdateSchema.safeParse(parseBusData(event.data));
  queryClient.invalidateQueries({ queryKey: [...THINK_TANK_KEYS.all, "list"] });
  // A committed synthesis or a deleted room changes judge chats' results.
  queryClient.invalidateQueries({ queryKey: [...THINK_TANK_KEYS.all, "results"] });
  if (!parsed.success) {
    queryClient.invalidateQueries({ queryKey: THINK_TANK_KEYS.all });
    return;
  }
  if (parsed.data.deleted) {
    queryClient.removeQueries({ queryKey: THINK_TANK_KEYS.room(parsed.data.room_id) });
    // Room drafts are browser state with no other cleanup boundary (INV §1).
    useAnnotationStore.getState().discard(`room:${parsed.data.room_id}`);
    const owner = ownerKey("room", parsed.data.room_id);
    void restoreDrafts().then(async () => {
      const count = listDrafts(owner).length;
      if (count > 0 && window.location.pathname.includes(encodeURIComponent(parsed.data.room_id))) {
        useUiStore.getState().pushError("Think Tank deleted", `${count} unsaved file edit${count === 1 ? " was" : "s were"} removed with the room.`);
      }
      await purgeOwnerDrafts(owner);
    });
    fileTabs.dropOwner(owner);
    return;
  }
  queryClient.invalidateQueries({ queryKey: THINK_TANK_KEYS.room(parsed.data.room_id) });
}

export function onThinkTankActivity(event: MessageEvent<string>) {
  const parsed = thinkTankUpdateSchema.safeParse(parseBusData(event.data));
  if (parsed.success) noteThinkTankActivity(queryClient, parsed.data.room_id);
}

// A federation source changed on disk (or was refreshed/bound): invalidate the
// project-scoped config-source queries so the Settings panel re-fetches the
// effective view, health and inventory. Invalidating the prefix key covers
// every project's query.
export function onConfigSourceUpdate() {
  queryClient.invalidateQueries({ queryKey: ["config-sources"] });
}

export function onNotification(event: MessageEvent<string>, discoverUnsavedPermission: (notification: NotificationPayload) => void) {
  const envelope = JSON.parse(event.data) as BusEvent<NotificationPayload>;
  const received = envelope.data;
  const notification = received.notification_type === "pipeline_needs_attention" && received.body
    ? { ...received, body: pipelineAttentionText(received.body) }
    : received;
  discoverUnsavedPermission(notification);
  const cfg = queryClient.getQueryData<Config>(QUERY_KEYS.config);
  if (cfg?.notifications?.muted?.[notificationMuteKey(notification.notification_type)]) return;
  const agentId = notificationAgentId(notification);
  const questionId = notification.notification_type === "question_required" ? notification.question_id : undefined;
  if (agentId && questionId && !noticeQuestionOnce(agentId, questionId)) return;

  const canDesktop =
    cfg?.notifications?.desktop_enabled !== false &&
    typeof document !== "undefined" &&
    document.visibilityState === "hidden" &&
    "Notification" in window &&
    Notification.permission === "granted";
  if (canDesktop) {
    const tag = questionId ? `${notification.agent_id}:question:${questionId}` : notification.agent_id;
    const desktop = new Notification(notification.title, { body: notification.body, tag });
    if (agentId) {
      desktop.onclick = () => {
        window.focus();
        openAgentConversation(agentId, questionId);
        desktop.close();
      };
    }
    return;
  }
  useUiStore.getState().pushToast(notification);
}

function parseBusData(raw: string): unknown {
  try {
    return (JSON.parse(raw) as BusEvent<unknown>).data;
  } catch {
    return undefined;
  }
}
