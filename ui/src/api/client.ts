import type { AnnotationBatch, ArchiveProjectGroup, ArchiveResult, AvailableCommand, AttachmentDescriptor, Capabilities, FileContent, Layout, QuestionRequest, TrackedFile, TranscriptEvent } from "./types";
import type { ProjectResponse, WorktreeStatus } from "../schemas/project";
import { useAgentStore } from "../store/agentStore";
import { useUiStore } from "../store/uiStore";
import { reportBrowserDiagnostic, type BrowserDiagnosticOperation } from "../lib/browserDiagnostics";
import { blobReadable } from "../lib/readableBlob";

async function json<T>(input: RequestInfo, init?: RequestInit): Promise<T> {
  const response = await fetch(input, init);
  if (!response.ok) {
    // Session routes return the §7.7 nested envelope { error: { code, message } };
    // surface that message so callers can show a meaningful toast instead of a
    // bare status line. Fall back to the status text if the body isn't JSON.
    let message = `${response.status} ${response.statusText}`;
    let code = "";
    let details: Record<string, unknown> | undefined;
    try {
      const body = (await response.json()) as { error?: { code?: string; message?: string; details?: Record<string, unknown> } };
      code = body?.error?.code ?? "";
      details = body?.error?.details;
      if (body?.error?.message) message = body.error.message;
    } catch {
      /* non-JSON body — keep the status line */
    }
    // status lets a reader tell an unknown record (404) from a failed read.
    throw Object.assign(new Error(message), { status: response.status, code, details });
  }
  return (await response.json()) as T;
}

export function getCurrentSessions() {
  return json<Array<{ agent: { agent_id: string; name: string } }>>("/api/sessions");
}

// WorktreeStartNotice is present on a launch/resume/switch response only when
// the start had to recreate the project's owned checkout (FS-19.R7).
export interface WorktreeStartNotice {
  recreated: boolean;
  branch?: string;
  warning?: string;
}

// reportWorktreeRecreated is the one place a start response's checkout
// recreation reaches the person, so no start path re-materializes silently.
// A create response confirms its agent before the agent's state event may have
// reached this client; a desktop launch or clone records it so the chat route it
// opens waits for that state instead of reporting the agent missing (FS-02.R86).
// The phone keeps its own agent state and never records one.
export function expectCreatedAgent<T extends { agent: { agent_id: string } }>(resp: T): T {
  useAgentStore.getState().expectAgent(resp.agent.agent_id);
  return resp;
}

// agentExists asks the server whether an agent is current: true or false, or
// undefined when the answer could not be read.
export async function agentExists(agentId: string): Promise<boolean | undefined> {
  try {
    const response = await fetch(`/api/sessions/${encodeURIComponent(agentId)}`);
    if (response.ok) return true;
    if (response.status === 404) return false;
  } catch {
    // An unreadable answer settles nothing; the next hydration asks again.
  }
  return undefined;
}

export function reportWorktreeRecreated<T extends { worktree?: WorktreeStartNotice }>(agentId: string, resp: T): T {
  const notice = resp.worktree;
  if (notice?.recreated) {
    const branch = notice.branch ? ` from branch ${notice.branch}` : "";
    const setup = notice.warning ? ` Setup command warning: ${notice.warning}` : "";
    useUiStore.getState().pushNotice(
      "Worktree checkout recreated",
      `The project's checkout was missing, so Chuck recreated it${branch} before starting.${setup}`,
      agentId,
    );
  }
  return resp;
}

// Layout replaces the whole record. Keep writes ordered across grid mounts,
// and let a newly opened grid read only after the departing grid's save settles.
let layoutWrites: Promise<void> = Promise.resolve();
let layoutRead: Promise<Layout> | undefined;

export async function getLayout() {
  await layoutWrites;
  layoutRead ??= json<Layout>("/api/layout").finally(() => { layoutRead = undefined; });
  return layoutRead;
}

export function putLayout(layout: Layout) {
  const body = JSON.stringify(layout);
  const result = layoutWrites.then(() => json<Layout>("/api/layout", {
    method: "PUT",
    headers: { "Content-Type": "application/json" },
    body,
  }));
  // Callers still receive failures; one failed save cannot block later work.
  layoutWrites = result.then(() => undefined, () => undefined);
  return result;
}

export function getTranscript(agentId: string, includeMeta = false) {
  const suffix = includeMeta ? "?include_meta=true" : "";
  // unretained_permissions are live requests whose record did not commit; they
  // are approvable but never history (TS-03.R73).
  return json<{ agent_id: string; events: TranscriptEvent[]; unretained_permissions?: TranscriptEvent[]; history_revision?: number; pending_questions?: QuestionRequest[] }>(`/api/sessions/${agentId}/transcript${suffix}`);
}

/** Answers or skips a pending question; 409 when no longer pending, 422
 * `invalid_answer` naming the field (TS-03.R97). */
export function answerQuestion(agentId: string, body: { question_id: string; action: "answer" | "skip"; answers?: Record<string, unknown> }) {
  return json<{ question_id: string; outcome: string }>(`/api/sessions/${encodeURIComponent(agentId)}/question`, {
    method: "POST", headers: { "Content-Type": "application/json" }, body: JSON.stringify(body),
  });
}

/** The edit-last operation's state (FS-01.R61). `text` returns for recovery. */
export interface EditResult {
  agent_id: string;
  request_id: string;
  phase: "preparing" | "rewinding" | "committing" | "committed" | "aborted";
  revision: number;
  delivery: "pending" | "sent" | "held" | "released" | "failed" | "unknown";
  active: "original" | "revised";
  reason?: string;
  text?: string;
}

/** Replaces the last sent message in this conversation (202 → EditResult). */
export function editLastMessage(agentId: string, body: { request_id: string; message_seq: number; expected_revision: number; text: string }) {
  return json<EditResult>(`/api/sessions/${encodeURIComponent(agentId)}/edit-last`, {
    method: "POST", headers: { "Content-Type": "application/json" }, body: JSON.stringify(body),
  });
}

/** Ends an aborted edit's recovery offer once the person holds its text (FS-01.R61). */
export async function acknowledgeEdit(agentId: string, requestId: string) {
  const response = await fetch(`/api/sessions/${encodeURIComponent(agentId)}/edit-last/${encodeURIComponent(requestId)}/acknowledge`, { method: "POST" });
  if (!response.ok && response.status !== 404) throw new Error(`Could not dismiss the edit: ${response.status}`);
}

export function getEditStatus(agentId: string, requestId: string) {
  return json<EditResult>(`/api/sessions/${encodeURIComponent(agentId)}/edit-last/${encodeURIComponent(requestId)}`);
}

/** A bounded transcript window (FS-20.R13); the pending permission and latest
 * reply are derived from the whole session, so they hold before the window. */
export interface TranscriptWindow {
  agent_id: string;
  events: TranscriptEvent[];
  has_more: boolean;
  pending_permission: TranscriptEvent | null;
  /** Live questions from the runtime registry (TS-03.R97). */
  pending_questions?: QuestionRequest[];
  latest_assistant: string;
  history_revision?: number;
}

export function getTranscriptWindow(agentId: string, window: { limit: number; beforeSeq?: number; sinceSeq?: number }, signal?: AbortSignal) {
  const params = new URLSearchParams({ limit: String(window.limit) });
  if (window.beforeSeq) params.set("before_seq", String(window.beforeSeq));
  if (window.sinceSeq) params.set("since_seq", String(window.sinceSeq));
  return json<TranscriptWindow>(`/api/sessions/${agentId}/transcript?${params}`, signal ? { signal } : undefined);
}

// launchAgent POSTs a new session (techspec §7.1). Used by Clone to spin up a new
// agent from an existing one's config; the server auto-suggests a name when omitted.
export function launchAgent(body: {
  role: string;
  project: string;
  backend?: string;
  model?: string;
  effort?: string;
  fast?: boolean;
  interface?: string;
  name?: string;
  group?: string;
}) {
  return json<{ agent: { agent_id: string; name: string }; worktree?: WorktreeStartNotice }>("/api/sessions", {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify(body),
  }).then((resp) => reportWorktreeRecreated(resp.agent.agent_id, resp));
}

export function setSessionConfig(agentId: string, body: { effort?: string; fast?: boolean }) {
  return json<{ effort?: string; fast: boolean }>(`/api/sessions/${agentId}/session-config`, {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify(body),
  });
}

export type SessionModes = { current: string; options: { id: string; name: string; description: string }[] };

// The live session's provider-advertised permission modes (FS-03.R88, TS-03.R70).
export async function getSessionModes(agentId: string): Promise<SessionModes> {
  const modes = await json<SessionModes>(`/api/sessions/${agentId}/modes`);
  return { current: modes.current ?? "", options: modes.options ?? [] };
}

export function setSessionMode(agentId: string, mode: string) {
  return json<SessionModes>(`/api/sessions/${agentId}/mode`, {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify({ mode }),
  });
}

export function renameAgent(agentId: string, name: string) {
  return json<unknown>(`/api/sessions/${agentId}/rename`, {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify({ name }),
  });
}

export function updateAgentIdentity(agentId: string, body: { name?: string; group?: string }) {
  return json<unknown>(`/api/sessions/${agentId}/identity`, {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify(body),
  });
}

/** Relabels every active member of one project group at once (FS-02.R87, TS-03.R98). */
export function renameGroup(project: string, group: string, to: string) {
  return json<{ project: string; group: string; to: string; agent_ids: string[] }>(
    `/api/projects/${encodeURIComponent(project)}/groups/rename`,
    { method: "POST", headers: { "Content-Type": "application/json" }, body: JSON.stringify({ group, to }) },
  );
}

export type GroupActionResult = { project: string; group: string; results: Array<{ agent_id: string; ok: boolean; error?: { code: string; message: string } }> };

export function actOnGroup(project: string, group: string, action: "stop" | "archive") {
  return json<GroupActionResult>(
    `/api/projects/${encodeURIComponent(project)}/groups/${action}`,
    { method: "POST", headers: { "Content-Type": "application/json" }, body: JSON.stringify({ group }) },
  );
}

export function switchRuntime(agentId: string, body: { interface?: string; backend?: string; model?: string; effort?: string }) {
  return json<{ history_handoff: "native_resume" | "primer"; worktree?: WorktreeStartNotice }>(`/api/sessions/${agentId}/switch-runtime`, {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify(body),
  }).then((resp) => reportWorktreeRecreated(agentId, resp));
}

export function getCapabilities() {
  return json<Capabilities>("/api/capabilities");
}

export function stopAgent(agentId: string, generation?: string) {
  const query = generation === undefined ? "" : `?expected_generation=${encodeURIComponent(generation)}`;
  return json<unknown>(`/api/sessions/${agentId}/stop${query}`, { method: "POST" });
}

/** What the server did with a submitted prompt (TS-03.R38): ran it now, held
 * it as the next turn because the agent was working, or queued it for the
 * agent's waiting assignment, whose continuation delivers it (TS-09.R69). */
export type PromptDelivery = "sent" | "held" | "queued" | "quota_pending" | "released" | "failed" | "unknown";

/** Shown while an accepted message waits for its assignment to continue. */
export const QUEUED_FOR_ASSIGNMENT_NOTICE = "Queued — it will be delivered when the agent's assignment continues.";

/** What the adapter did with a steered message (TS-03.R39): injected it into the
 * running turn, or started a fresh turn because that one had already ended. */
export type SteerOutcome = "steered" | "new_turn";

export type PromptResult = { accepted: true; agent_id: string; delivery: PromptDelivery; after_seq: number; held_id?: string; request_id?: string; attachments?: AttachmentDescriptor[]; attachment_delivery?: "held" | "queued" | "claimed" | "writing" | "submitted" | "released" | "failed" | "unknown" };
export type RecoveryPrompt = { text: string; request_id: string; attachments?: AttachmentDescriptor[]; delivery?: string };
/** A person's message retained for the agent's assignment and not yet delivered (GOAL-LED-11). */
export type QueuedPrompt = { request_id: string; text: string; assignment_task_id: string; attachments: AttachmentDescriptor[] };
export type ChatQueueEntry = { held_id: string; request_id: string; revision: number; after_seq: number; text: string; attachments: AttachmentDescriptor[]; delivery: "held" | "claimed"; manual_admission?: boolean };
export type HeldPrompt = { agent_id: string; text: string; after_seq: number; held_id?: string; request_id?: string; attachments?: AttachmentDescriptor[]; recovery?: RecoveryPrompt; queued?: QueuedPrompt[]; queued_more?: boolean; chat_queue?: ChatQueueEntry[]; recoveries?: RecoveryPrompt[]; recoveries_cursor?: string };
export type WithdrawnPrompt = { accepted: true; agent_id: string; withdrawn: boolean; message?: { held_id?: string; text: string; attachments: AttachmentDescriptor[]; request_id?: string }; handoff_token?: string; handoff_expires_at?: string };
export type PromptFile = { name: string; blob: Blob };

function multipartBody(text: string, files: PromptFile[], requestId: string, extra = {}) {
  const form = new FormData();
  const declared = files.map((file, index) => ({ part: `file_${index}`, name: file.name }));
  form.append("message", JSON.stringify({ request_id: requestId, text, files: declared, ...extra }));
  files.forEach((file, index) => form.append(`file_${index}`, file.blob, file.name));
  return form;
}

export function encodePrompt(text: string, files: PromptFile[], requestId: string, tracked = false): RequestInit {
  const extra = tracked ? { track_draft_admission: true } : {};
  const headers: Record<string, string> = tracked ? { "X-Chuck-Draft-Send-ID": requestId } : {};
  if (files.length) {
    if (files.length > 10) throw new Error("A message can include up to 10 files.");
    if (files.some(file => file.blob.size > 10 * 1024 * 1024)) throw new Error("Each file must be 10 MiB or smaller.");
    if (files.reduce((total, file) => total + file.blob.size, 0) > 25 * 1024 * 1024) throw new Error("The combined files must be 25 MiB or smaller.");
    const body = multipartBody(text, files, requestId, extra);
    if (new TextEncoder().encode(String(body.get("message"))).length > 64 * 1024) {
      throw new Error("Message metadata exceeds 64 KiB. Shorten the message or remove files.");
    }
    return { method: "POST", headers, body };
  }
  const body = JSON.stringify({ text, request_id: requestId, ...extra });
  if (new TextEncoder().encode(body).length > 1024 * 1024) throw new Error("Message exceeds 1 MiB. Shorten the message.");
  return { method: "POST", headers: { ...headers, "Content-Type": "application/json" }, body };
}

export function dispatchPrompt(agentId: string, request: RequestInit) {
  return sendMessageRequest<PromptResult>("prompt", `/api/sessions/${encodeURIComponent(agentId)}/prompt`, request);
}

function messageRequestId(body: RequestInit["body"]): string | undefined {
  try {
    const raw = body instanceof FormData ? body.get("message") : body;
    const id = typeof raw === "string" ? (JSON.parse(raw) as { request_id?: unknown }).request_id : undefined;
    return typeof id === "string" ? id : undefined;
  } catch {
    return undefined;
  }
}

async function unreadableUpload(body: RequestInit["body"]) {
  if (!(body instanceof FormData)) return false;
  for (const value of body.values()) {
    if (typeof value !== "string" && !(await blobReadable(value))) return true;
  }
  return false;
}

export const ATTACHMENT_UNREADABLE_MESSAGE = "an attached file could not be read. Remove it and attach it again";

// A rejected fetch never produced an HTTP answer. Name whether the browser
// could not read an attached file or the transport failed, correlated by
// request ID and without names or contents (TS-03.R92, INV §22).
async function sendMessageRequest<T>(operation: BrowserDiagnosticOperation, url: string, init: RequestInit): Promise<T> {
  try {
    return await json<T>(url, init);
  } catch (reason) {
    if (!(reason instanceof TypeError)) throw reason;
    const unreadable = await unreadableUpload(init.body);
    reportBrowserDiagnostic("send_failed", { operation, failure: unreadable ? "attachment_unreadable" : "transport", request_id: messageRequestId(init.body) });
    if (unreadable) throw Object.assign(new Error(ATTACHMENT_UNREADABLE_MESSAGE), { code: "attachment_unreadable" });
    throw reason;
  }
}

export async function sendPrompt(agentId: string, text: string, files: PromptFile[] = [], requestId?: string) {
  return dispatchPrompt(agentId, encodePrompt(text, files, requestId ?? crypto.randomUUID()));
}

export function sendRecoveredPrompt(agentId: string, recovery: RecoveryPrompt, requestId: string) {
  return sendMessageRequest<PromptResult>("prompt", `/api/sessions/${encodeURIComponent(agentId)}/prompt`, {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify({
      request_id: requestId,
      recovery_request_id: recovery.request_id,
      text: recovery.text,
      attachment_ids: (recovery.attachments ?? []).map((file) => file.id),
    }),
  });
}

export function getHeldPrompt(agentId: string, cursor?: string, signal?: AbortSignal) {
  const query = cursor ? `?recoveries_cursor=${encodeURIComponent(cursor)}` : "";
  return json<HeldPrompt>(`/api/sessions/${encodeURIComponent(agentId)}/prompt${query}`, { signal });
}

export type DraftAdmission = "accepted" | "refused" | "unresolved";

export async function getDraftAdmission(agentId: string, requestId: string) {
  const result = await json<{ draft_admission: DraftAdmission }>(
    `/api/sessions/${encodeURIComponent(agentId)}/prompt?recovery_request_id=${encodeURIComponent(requestId)}`,
    { signal: AbortSignal.timeout(5000) },
  );
  return result.draft_admission ?? "unresolved";
}

export async function getPromptRecoveryStatus(agentId: string, requestId: string) {
  const result = await json<{ recovery_status: "offered" | "pending" | "settled" | "unavailable" }>(
    `/api/sessions/${encodeURIComponent(agentId)}/prompt?recovery_request_id=${encodeURIComponent(requestId)}`,
  );
  return result.recovery_status;
}

/** Admitted to a provider turn: the reply comes at the claim, before the
 * write, so claimed and writing are as sent as submitted (TS-03.R99). */
export function admittedAttachmentDelivery(status: PromptResult["attachment_delivery"]) {
  return status === "claimed" || status === "writing" || status === "submitted";
}

export function unacceptedInputDelivery(result: PromptResult | SteerResult) {
  if ("delivery" in result && result.delivery === "quota_pending") return;
  const status = result.attachment_delivery ?? ("delivery" in result ? result.delivery : undefined);
  if (status === "released" || status === "failed" || status === "unknown") return status;
}

/** Withdraws the agent's held follow-up. A no-op when nothing is held. */
export function withdrawPrompt(agentId: string, heldId?: string, revision?: number) {
  const query = new URLSearchParams();
  if (heldId) query.set("held_id", heldId);
  if (revision !== undefined) {
    query.set("revision", String(revision));
    query.set("handoff", "draft");
  }
  return json<WithdrawnPrompt>(`/api/sessions/${encodeURIComponent(agentId)}/prompt${query.size ? `?${query}` : ""}`, { method: "DELETE" });
}

export function settleDraftHandoff(agentId: string, requestId: string, token: string, release = false) {
  const query = new URLSearchParams({ recovery_request_id: requestId, handoff_token: token });
  if (release) query.set("handoff", "release");
  return json<unknown>(`/api/sessions/${encodeURIComponent(agentId)}/prompt?${query}`, { method: "DELETE" });
}

export function sendQueueHead(agentId: string, head: ChatQueueEntry, requestId: string) {
  return dispatchPrompt(agentId, { method: "POST", headers: { "Content-Type": "application/json" },
    body: JSON.stringify({ text: "", admit: "head", held_id: head.held_id, expected_revision: head.revision, request_id: requestId }) });
}

export function editQueuedPrompt(agentId: string, entry: ChatQueueEntry, text: string, retained: string[], files: PromptFile[], requestId: string) {
  const fields = { held_id: entry.held_id, expected_revision: entry.revision, attachment_ids: retained };
  return sendMessageRequest<{ held_id: string; revision: number }>("queue_edit", `/api/sessions/${encodeURIComponent(agentId)}/prompt`, files.length
    ? { method: "PATCH", body: multipartBody(text, files, requestId, fields) }
    : { method: "PATCH", headers: { "Content-Type": "application/json" }, body: JSON.stringify({ request_id: requestId, text, ...fields }) });
}
export function dismissPromptRecovery(agentId: string, requestId: string) {
  return json<unknown>(`/api/sessions/${encodeURIComponent(agentId)}/prompt?recovery_request_id=${encodeURIComponent(requestId)}`, { method: "DELETE" });
}

export function attachmentURL(agentId: string, attachmentId: string) {
  return `/api/sessions/${encodeURIComponent(agentId)}/attachments/${encodeURIComponent(attachmentId)}`;
}

export function localImageURL(agentId: string, path: string) {
  return `/api/sessions/${encodeURIComponent(agentId)}/image?path=${encodeURIComponent(path)}`;
}

/** Steers the running turn. An empty text delivers the held message instead,
 * which is the only way to send one (TS-03.R39). */
export type SteerResult = { accepted: true; agent_id: string; outcome: SteerOutcome; request_id?: string; attachments?: AttachmentDescriptor[]; attachment_delivery?: PromptResult["attachment_delivery"] };

export function steerPrompt(agentId: string, text: string, files: PromptFile[] = [], requestId?: string, heldId?: string, revision?: number) {
  const url = `/api/sessions/${encodeURIComponent(agentId)}/steer`;
  if (files.length) {
    return sendMessageRequest<SteerResult>("steer", url, { method: "POST", body: multipartBody(text, files, requestId ?? crypto.randomUUID()) });
  }
  return sendMessageRequest<SteerResult>("steer", url, {
    method: "POST", headers: { "Content-Type": "application/json" }, body: JSON.stringify({ text, request_id: heldId ? requestId : requestId ?? crypto.randomUUID(), held_id: heldId, expected_revision: revision }),
  });
}

/** Clones an agent as a native fork of its conversation at the latest completed
 * turn (FS-01.R36). The server derives every setting from the source. */
export function cloneAgent(agentId: string) {
  return json<{ agent: { agent_id: string }; history_handoff: "native_fork"; forked_from_agent_id: string; forked_from_seq: number }>(
    `/api/sessions/${agentId}/clone`,
    { method: "POST" },
  );
}

/** Clones an agent ending at a chosen completed turn: Fork from here, or Edit
 * with the next message's text returned for the new composer (TS-03.R86). */
export function cloneAgentAt(agentId: string, at: { through_seq: number; compose_from_seq?: number }) {
  return json<{ agent: { agent_id: string }; forked_from_seq: number; compose_text?: string }>(
    `/api/sessions/${agentId}/clone`,
    { method: "POST", headers: { "Content-Type": "application/json" }, body: JSON.stringify(at) },
  );
}

/** Asks the runtime to stop one background task. 202 means accepted; the
 * durable task-state event that follows is the terminal truth (TS-03.R44). */
export function stopBackgroundTask(agentId: string, taskId: string, activityId?: string, generation?: string) {
  return json<{ accepted: true }>(`/api/sessions/${agentId}/background-task-stop`, {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify({ task_id: taskId, activity_id: activityId, generation }),
  });
}

export type CancelTarget =
  | { target: "turn" }
  | { target: "quota_continuation"; episode_id: string; revision: number };

export function cancelTurn(agentId: string, body: CancelTarget) {
  return json<{ cancelled: boolean }>(`/api/sessions/${agentId}/cancel`, {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify(body),
  });
}

export function decidePermission(agentId: string, toolCallId: string, decision: "approve" | "deny") {
  return json<unknown>(`/api/sessions/${agentId}/permission`, {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify({ tool_call_id: toolCallId, decision }),
  });
}

export function sendAnnotations(agentId: string, batch: AnnotationBatch) {
  return json<{ accepted: true; seq: number; delivery?: "sent" | "held" | "steered" | "new_turn" | "queued" }>(`/api/sessions/${agentId}/annotations`, {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify(batch),
  });
}

export function validateAnnotations(agentId: string, batch: AnnotationBatch) {
  return json<{ valid: true }>(`/api/sessions/${agentId}/annotations/validate`, {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify(batch),
  });
}

export function searchArchive(q: string, limit = 50, offset = 0, signal?: AbortSignal) {
  const params = new URLSearchParams({ limit: String(limit), offset: String(offset) });
  if (q) params.set("q", q);
  return json<{ query: string; search_mode: "full_text" | "metadata"; total: number; limit: number; offset: number; results: ArchiveProjectGroup[] }>(
    `/api/archive?${params}`,
    { signal },
  );
}

export function searchArchiveProject(project: string, q: string, limit = 50, offset = 0, signal?: AbortSignal, view?: "project_search") {
  const params = new URLSearchParams({ limit: String(limit), offset: String(offset) });
  if (view) params.set("view", view);
  if (q) params.set("q", q);
  return json<{ search_mode: "full_text" | "metadata"; total: number; limit: number; offset: number; results: ArchiveResult[] }>(`/api/archive/projects/${encodeURIComponent(project)}?${params}`, { signal });
}

export function archiveAgent(agentId: string) { return json<unknown>(`/api/sessions/${agentId}/archive`, { method: "POST" }); }
export function restoreAgent(agentId: string) { return json<unknown>(`/api/sessions/${agentId}/restore`, { method: "POST" }); }
// deleteCheckout is sent only when the person consented in the archive dialog;
// its absence never deletes a Chuck-owned checkout (FS-19.R8).
export type CheckoutConsent = {
  deleteCheckout: boolean;
  dirtyKnown?: boolean;
  dirty?: boolean;
};

export function archiveProject(project: string, consent: CheckoutConsent = { deleteCheckout: false }) {
  const body: Record<string, boolean> = { delete_checkout: consent.deleteCheckout };
  if (consent.deleteCheckout) {
    body.dirty_known = consent.dirtyKnown ?? false;
    body.dirty = consent.dirty ?? false;
  }
  return json<{
    project: ProjectResponse;
    stopped_agent_ids: string[];
    archived_agent_ids: string[];
    checkout_deleted?: boolean;
    checkout_warning?: string;
  }>(`/api/projects/${encodeURIComponent(project)}/archive`, {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify(body),
  });
}

// ---- Worktree projects (FS-19 / TS-12 §3) ----

export function getWorktreeStatus(project: string) {
  return json<WorktreeStatus>(`/api/projects/${encodeURIComponent(project)}/worktree`);
}

export function forkWorktreeProject(project: string, body: { title: string; branch: string; base: string }) {
  return json<{ project: ProjectResponse; branch: string; base: string; warning?: string }>(
    `/api/projects/${encodeURIComponent(project)}/worktree-fork`,
    { method: "POST", headers: { "Content-Type": "application/json" }, body: JSON.stringify(body) },
  );
}
export function restoreProject(project: string) { return json<ProjectResponse>(`/api/projects/${encodeURIComponent(project)}/restore`, { method: "POST" }); }

export function resumeAgent(agentId: string) {
  return json<{ agent: unknown; running: unknown; status: unknown; resumed: boolean; worktree?: WorktreeStartNotice }>(
    `/api/sessions/${agentId}/resume`,
    { method: "POST", headers: { "Content-Type": "application/json" }, body: "{}" },
  ).then((resp) => reportWorktreeRecreated(agentId, resp));
}

export type TrackedFilesResult = { agent_id: string; files: TrackedFile[]; workspace_root?: string };

export function getTrackedFiles(agentId: string) {
  return json<TrackedFilesResult>(`/api/sessions/${agentId}/files`);
}


// searchSessionFiles backs the composer `@` picker: bounded, ranked relative paths
// from the chat session's working directory (TS-03.R24). The query is sent as text.
// `shared_files` adds the project's shared folder (TS-03.R96): absolute `path`
// plus `rel` under the shared root. A missing or null field reads as empty.
export type SharedFileResult = { path: string; rel: string };

export async function searchSessionFiles(agentId: string, query: string) {
  const res = await json<{ agent_id: string; files?: string[] | null; shared_files?: SharedFileResult[] | null }>(
    `/api/sessions/${agentId}/file-search?q=${encodeURIComponent(query)}`,
  );
  return { agent_id: res.agent_id, files: res.files ?? [], shared_files: res.shared_files ?? [] };
}

export function openFileInBrowser(agentId: string, path: string) {
  return json<{ path: string }>(`/api/sessions/${encodeURIComponent(agentId)}/file/open-browser`, {
    method: "POST", headers: { "Content-Type": "application/json" }, body: JSON.stringify({ path }),
  });
}

export function openSourceFileInBrowser(roomId: string, sourceId: string, path: string) {
  return json<{ path: string }>(`/api/think-tanks/${encodeURIComponent(roomId)}/sources/${encodeURIComponent(sourceId)}/file/open-browser`, {
    method: "POST", headers: { "Content-Type": "application/json" }, body: JSON.stringify({ path }),
  });
}

// getFileContent backs the chat file viewer: one bounded, read-only file snapshot
// (TS-03.R40, FS-03.R52/R55). A relative path resolves from the session's recorded
// working directory; an absolute path is read with local process authority and is
// not confined to it (TS-03.R48, FS-03.R64). The response is JSON — no route
// serves file bytes under a caller-influenced content type.
export function getFileContent(agentId: string, path: string) {
  return json<FileContent>(
    `/api/sessions/${agentId}/file?path=${encodeURIComponent(path)}`,
  );
}

export function probeFileContent(agentId: string, path: string) {
  return json<import("./types").FileProbe>(`/api/sessions/${encodeURIComponent(agentId)}/file?path=${encodeURIComponent(path)}&probe=1`);
}

export function probeSourceFile(roomId: string, sourceId: string, path: string) {
  return json<import("./types").FileProbe>(`/api/think-tanks/${encodeURIComponent(roomId)}/sources/${encodeURIComponent(sourceId)}/file?path=${encodeURIComponent(path)}&probe=1`);
}

export function saveFileContent(agentId: string, path: string, base_revision: string, content: string) {
  return json<FileContent>(`/api/sessions/${encodeURIComponent(agentId)}/file`, {
    method: "PUT", headers: { "Content-Type": "application/json" }, body: JSON.stringify({ path, base_revision, content }),
  });
}

export function saveSourceFile(roomId: string, sourceId: string, path: string, base_revision: string, content: string) {
  return json<FileContent>(`/api/think-tanks/${encodeURIComponent(roomId)}/sources/${encodeURIComponent(sourceId)}/file`, {
    method: "PUT", headers: { "Content-Type": "application/json" }, body: JSON.stringify({ path, base_revision, content }),
  });
}

// getAvailableCommands backs the composer `#` picker: the running chat agent's
// latest ACP command/skill snapshot (TS-03.R24). A stopped/non-chat agent errors,
// which the composer treats as "no commands". Agent chat composers request the
// `composer` projection, which may report inline names (TS-03.R95).
export function getAvailableCommands(agentId: string, purpose?: "composer") {
  return json<{ agent_id: string; commands: AvailableCommand[]; inline_names?: boolean }>(
    `/api/sessions/${agentId}/available-commands${purpose ? `?purpose=${purpose}` : ""}`,
  );
}
