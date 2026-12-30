import type { QuotaWireState } from "../lib/quota";
import type { PipelineWorkspace } from "../schemas/pipeline";

export type AgentStatus = "busy" | "idle" | "waiting_input" | "done" | "error" | "unknown";

/** Ephemeral `runtime_activity` SSE payload (TS-03.R44): no transcript seq. */
export interface RuntimeActivity {
  agent_id: string;
  generation: string;
  activity_id?: string;
  span_id: string;
  kind: "reasoning_delta";
  delta: string;
}

export interface RuntimeCapabilities {
  /** Absent when the runtime never reported fork support (unknown, not false);
   * the server's `clone`/`edit` affordances carry the resulting reason. */
  fork?: boolean;
  subagents: boolean;
  background_tasks: boolean;
  background_task_stop: boolean;
  background_task_stop_refusal?: "adapter_method_unsupported" | "codex_cli_method_unsupported";
  file_change_reports: boolean;
  image_input?: boolean;
  /** The adapter can prove a turn is complete before a later Edit (FS-01.R61). */
  complete_turn_fork?: boolean;
  /** The runtime can rewind its conversation in place for a later Edit (FS-01.R63). */
  session_rewind?: boolean;
  antigravity_history?: {
    head_fork: boolean;
    historical_fork: boolean;
    first_edit: boolean;
    later_edit: boolean;
  };
}

export interface AttachmentCapabilities {
  /** Absent for older snapshots; the server revalidates after waking the agent. */
  image_input?: boolean;
  files: boolean;
  max_files: number;
  max_file_bytes: number;
  max_total_bytes: number;
  max_pixels: number;
  mime_types?: string[];
}

export interface AgentState {
  side_chat?: import("../features/sideChat/api").SideChatLink;
  agent_id: string;
  name: string;
  role: string;
  project: string;
  backend: string;
  model: string;
  effort?: string;
  fast: boolean;
  /** Whether the live session offers fast mode at all (FS-03.R46). False for a
   * stopped agent, which renders its settings as static text. */
  fast_available: boolean;
  /** Whether the live session's adapter advertises steering (FS-03.R50). False
   * for a stopped agent and for any adapter without the extension, both of which
   * render no Steer control rather than a disabled one. */
  steering_available: boolean;
  /** The session snapshot's normalized native capabilities (TS-03.R44); all
   * false when unknown, except image_input and fork, which stay absent. An affordance
   * only — the server revalidates. */
  runtime_capabilities?: RuntimeCapabilities;
  attachment_capabilities?: AttachmentCapabilities;
  /** Whether Clone is offered and, if not, why (FS-01.R36, TS-03.R43). */
  clone?: { available: boolean; reason: string; historical?: { available: boolean; reason: string } };
  /** Active conversation revision; an Edit names the one it saw (FS-01.R61). */
  history_revision?: number;
  /** Agent-level live gate for editing the last message (FS-01.R61). */
  edit?: { available: boolean; reason?: string };
  /** The edit in progress, if any. */
  edit_operation?: { request_id: string; phase: string; reason?: string };
  /** The newest edit that did not apply and whose text was not yet taken back (FS-01.R61). */
  edit_recovery?: { request_id: string; message_seq: number; text: string; reason?: string };
  /** Terminal cleanup a failed start or switch still owes; Stop retries it (FS-09.A65). */
  terminal_recovery?: { phase: "startup" | "switch"; reason: string };
  question_dispatch?: "sending" | "recovery_required";
  /** Driver saved with the last terminal session; Resume uses it by default. */
  terminal_driver?: string;
  interface: string;
  group?: string;
  created_at: string;
  /** Latest root conversation message in epoch milliseconds, projected by the desktop and phone streams. */
  last_message_at?: number;
  /** The person's newest message, from the same stream projection (TS-03.R101). */
  last_user_message?: string;
  running: boolean;
  pid?: number;
  session_id?: string;
  started_at?: string;
  generation?: string;
  tty?: string;
  driver?: string;
  state: AgentStatus;
  detail: string;
  quota?: QuotaWireState;
  /** The backend's shared subscription quota snapshot (FS-09.R83, TS-03.R85); absent
   * for a backend without one. Missing fields are unknown, never zero. */
  subscription_quota?: SubscriptionQuota;
  /** Conversation history health (TS-03.R73); absent is legacy unknown, not healthy. */
  history_state?: "ok" | "degraded";
  /** Bounded reason, present only while degraded. */
  history_reason?: string;
  last_trace?: string;
  busy_since?: string;
  /** When the state value last changed, in epoch milliseconds; absent when unknown (TS-03.R101). */
  state_since?: number;
  /** When the newest reply no one has opened arrived (FS-02.R92). */
  new_reply_at?: number;
  /** The open assigned task, otherwise the latest; `waiting_on` counts unfinished watched tasks. */
  task?: { name: string; state: string; waiting_on?: number };
  context_pct: number;
  /** Exact current token count (TS-03.R50); present together with `context_size` or
   * omitted entirely — never derive one from `context_pct`. */
  context_used?: number;
  /** Exact context-window size (TS-03.R50); present together with `context_used` or
   * omitted entirely. */
  context_size?: number;
  /** Running background commands in the live generation (FS-02.R83, TS-02.R59);
   * omitted when zero, stopped or archived. */
  background_running?: number;
  unread_messages?: number;
  last_sent_at?: string;
  updated_at: number;
	archived: boolean;
  removed?: boolean;
  hydrated?: boolean;
  pipeline?: {
    run_id: string;
    run_name: string;
    stage_id: string;
    attempt_id: string;
    attempt_no: number;
  };
  /** Retained run checkout this conversation is frozen to (TS-09.R65). */
  workspace?: PipelineWorkspace;
}

export type NotificationType = "done" | "waiting_input" | "permission_required" | "question_required" | "budget_exceeded" | "pipeline_needs_attention" | "pipeline_completed";

/** The mute key covering a notification type: questions share the permission
 * mute (TS-03.R97). */
export function notificationMuteKey(type: NotificationType): NotificationType {
  return type === "question_required" ? "permission_required" : type;
}

/** One normalized field of an agent question (TS-03.R97). A secret field
 * never carries a default. */
export interface QuestionField {
  key: string;
  kind: "text" | "single" | "multi" | "number" | "integer" | "boolean";
  title?: string;
  description?: string;
  required: boolean;
  default?: string | number | boolean | string[];
  options?: { value: string; title: string; description?: string }[];
  format?: "email" | "uri" | "date" | "date-time";
  min_length?: number;
  max_length?: number;
  minimum?: number;
  maximum?: number;
  min_items?: number;
  max_items?: number;
  note_for?: string;
  secret: boolean;
}

/** question_request payload and pending projection (TS-03.R97). */
export interface QuestionRequest {
  question_id: string;
  tool_call_id?: string;
  message: string;
  fields: QuestionField[];
  expires_at?: string;
  delivery?: "async";
  answer_mode?: QuestionAnswerMode;
  claimed?: boolean;
}

export type QuestionAnswerMode = "steer" | "follow_up";
export type QuestionOutcome = "answered" | "skipped" | "timed_out" | "cancelled" | "withdrawn" | "superseded" | "delivery_unknown";

/** question_resolved payload; a secret answer is `{hidden: true}`. */
export interface QuestionResolved {
  question_id: string;
  outcome: QuestionOutcome;
  request_id?: string;
  answers?: Record<string, string | number | boolean | string[] | { hidden: true }>;
}

export interface NotificationPayload {
  type: "notification";
  notification_type: NotificationType;
  agent_id: string;
  agent_name?: string;
  question_id?: string;
  delivery?: "async";
  address?: string;
  title: string;
  body?: string;
  detail?: Record<string, unknown>;
  ts: string;
}

export interface BusEvent<T = unknown> {
  type: "state_update" | "new_message" | "notification" | "pipeline_update" | "pipeline_proposal_update" | "ping";
  seq: number;
  ts: number;
  agent_id: string | null;
  data: T;
}

// RuntimeEvent is the raw wire shape emitted by the Go runtime (event.go) and
// delivered both over SSE `new_message` and by GET /api/sessions/{id}/transcript.
// The type-specific payload lives nested under `data` — it is NOT flattened on
// the wire. The UI must normalize this into a flat TranscriptEvent before render.
export interface RuntimeEvent {
  agent_id: string;
  seq: number;
  type: string;
  ts: string;
  data: Record<string, unknown>;
  /** Native child scope (TS-01.R35); root events omit both. */
  activity_id?: string;
  parent_activity_id?: string;
}

export interface AttachmentDescriptor {
  id: string;
  name: string;
  mime_type: string;
  size: number;
  sha256: string;
  kind: "image" | "file";
}

// TranscriptEvent is the flat, render-ready shape the store and renderers consume:
// `kind` plus the payload fields spread to the top level. normalizeEvent() maps a
// RuntimeEvent into this; locally-created events (e.g. the optimistic user message)
// are authored directly in this shape.
export interface TranscriptEvent {
  kind?: string;
  type?: string;
  seq?: number;
  ts?: string;
  message_id?: string;
  request_id?: string;
  echo_after_seq?: number;
  status_request_id?: string;
  status_check?: boolean;
  text?: string;
  delta?: string;
  // A permission request folds its decision; a question_request folds its outcome.
  resolved?: PermissionResolution | QuestionOutcome;
  activity_id?: string;
  parent_activity_id?: string;
  data?: unknown;
  attachments?: AttachmentDescriptor[];
  attachment?: AttachmentDescriptor;
  [key: string]: unknown;
}

export type PermissionResolution = "approve" | "deny" | "cancelled" | "timeout";

interface AnnotationDraftBase {
  excerpt: string;
  instruction: string;
  /** Set only on Think Tank room drafts: seq names a room entry or room
   *  activity record, and a file anchor names its retained source (FS-13.R26). */
  room_anchor?: "entry" | "activity" | "file";
  source_id?: string;
}

export type AnnotationDraft = AnnotationDraftBase & ({
  anchor_kind: "file";
  seq?: never;
  path: string;
  side?: never;
  start_line?: number;
  end_line?: number;
} | {
  anchor_kind?: never;
  seq: number;
  path?: string;
  side?: "old" | "new";
  start_line?: number;
  end_line?: number;
});

export interface AnnotationTarget {
  kind: "self" | "agent";
  agent_id?: string;
  /** Self target only: deliver into the running turn (FS-13.R37). */
  steer?: boolean;
  link_version?: number;
}

export interface AnnotationBatch {
  command_id?: string;
  omit_source_record?: boolean;
  annotations: AnnotationDraft[];
  overall_instruction?: string;
  target: AnnotationTarget;
}

export interface Layout {
  order: string[];
  density: { perRow: number; gap: number };
  groups?: Record<string, { collapsed: boolean }>;
  projectGroups?: Record<string, Record<string, { collapsed: boolean }>>;
  expanded?: string[];
}

export interface Capabilities {
  terminal: {
    available: boolean;
    default_driver: string;
    drivers: Record<string, boolean | { available: boolean; reason?: string }>;
  };
  // The local Finder reveal host action (TS-03.R94); absent means unsupported.
  reveal_in_finder?: boolean;
}

export interface ArchiveResult {
  agent_id: string;
  name: string;
  role: string;
  project: string;
  backend: string;
  model: string;
  effort?: string;
  fast: boolean;
  interface: string;
  group?: string;
  created_at: string;
  updated_at: string;
  turn_count: number;
  files_touched: number;
  commands_run: number;
  active: boolean;
	archived: boolean;
  matched_in?: string[];
  snippet?: string;
  search_ref?: SearchReference;
  location_status?: "reference" | "metadata_only" | "unavailable";
}

export interface SearchReference {
  document_id: string;
  content_sha256: string;
  start_byte: number;
  end_byte: number;
}

export interface ArchiveProjectGroup {
  project: string;
  title: string;
  color: [number, number, number];
  project_status: "active" | "archived" | "missing";
  archived_agent_count: number;
  results: ArchiveResult[];
}

export interface DiffRef {
  seq: number;
  tool_call_id: string;
}

export interface TrackedFile {
  path: string;
  edit_count: number;
  first_seq: number;
  last_seq: number;
  first_ts: string;
  last_ts: string;
  has_diff: boolean;
  diff_refs: DiffRef[];
}

// FileContent is GET /api/sessions/{id}/file's success payload (TS-03.R40).
// `path` is the relative form the viewer displays, `truncated` marks a bounded
// partial read of a larger file, and `language` is an extension-derived
// highlighting hint — empty when the extension is unknown. A validated raster
// image instead has empty text and an optional base64 image snapshot.
export interface FileContent {
  observed_revision?: string;
  revision?: string;
  editable?: boolean;
  edit_refusal?: string;
  agent_id: string;
  // Present on a project shared-file read (TS-03.R93).
  project_id?: string;
  path: string;
  size: number;
  mod_time: string;
  line_count: number;
  content: string;
  truncated: boolean;
  language: string;
  image?: { mime_type: string; data: string };
}

export interface FileProbe { path: string; observed_revision: string }

// AvailableCommand is one entry of the composer `#` command picker: an ACP
// command/skill advertised by the running chat agent (TS-03.R24 / FS-03.R33).
export interface AvailableCommand {
  name: string;
  description: string;
  input_hint?: string;
}

// Chuck mail detail on a `notice` with origin "chuck_mail" (FS-06.R45, TS-08.R161).
export type MailDirection = "received" | "sent" | "read";

export interface MailDetail {
  message_id?: string;
  from_name?: string;
  from_address?: string;
  to_name?: string;
  to_address?: string;
  subject: string;
  body: string;
  created_at?: string;
  wake: boolean;
}

export interface MailRecord {
  direction: MailDirection;
  messages: MailDetail[];
  error?: { code: string; message: string };
  truncated: boolean;
  starts_turn?: boolean;
}

/** One subscription window; each field is individually optional (TS-03.R85). */
export interface SubscriptionQuotaWindow {
  used_percent?: number;
  remaining_count?: number;
  reset_at?: string;
  observed_at?: string;
}

/** A backend scope's provider quota snapshot, as delivered (TS-03.R85). */
export interface SubscriptionQuota {
  provider: "claude" | "codex" | "antigravity";
  scope_id?: string;
  model_group?: { id: string; label: string };
  availability: "complete" | "partial" | "unavailable";
  windows: { five_hour: SubscriptionQuotaWindow; weekly: SubscriptionQuotaWindow };
  checked_at?: string;
  reason_code?: "unsupported_adapter" | "no_subscription" | "read_failed" | "read_timeout" | "unqualified";
}
