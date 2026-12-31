package state

import (
	"database/sql"
	"fmt"
	"strings"
)

type migration struct {
	version int
	sql     string
	apply   func(*sql.Tx) error
}

var migrations = []migration{
	{
		version: 1,
		sql: `
CREATE TABLE IF NOT EXISTS agents (
    agent_id   TEXT PRIMARY KEY,
    name       TEXT NOT NULL,
    role       TEXT NOT NULL,
    project    TEXT NOT NULL,
    backend    TEXT NOT NULL,
    model      TEXT NOT NULL,
    interface  TEXT NOT NULL,
    created_at TEXT NOT NULL,
    grp        TEXT NOT NULL DEFAULT ''
);

CREATE TABLE IF NOT EXISTS running (
    agent_id   TEXT PRIMARY KEY REFERENCES agents(agent_id) ON DELETE CASCADE,
    pid        INTEGER NOT NULL,
    session_id TEXT NOT NULL,
    interface  TEXT NOT NULL,
    tty        TEXT NOT NULL DEFAULT '',
    started_at TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS status (
    agent_id    TEXT PRIMARY KEY REFERENCES agents(agent_id) ON DELETE CASCADE,
    state       TEXT NOT NULL,
    detail      TEXT NOT NULL DEFAULT '',
    last_trace  TEXT NOT NULL DEFAULT '',
    busy_since  TEXT,
    context_pct REAL NOT NULL DEFAULT 0
);

CREATE TABLE IF NOT EXISTS messages (
    id         INTEGER PRIMARY KEY AUTOINCREMENT,
    from_agent TEXT NOT NULL REFERENCES agents(agent_id) ON DELETE CASCADE,
    to_agent   TEXT NOT NULL REFERENCES agents(agent_id) ON DELETE CASCADE,
    body       TEXT NOT NULL,
    created_at TEXT NOT NULL,
    read_at    TEXT
);

CREATE INDEX IF NOT EXISTS idx_messages_to ON messages(to_agent, read_at);
`,
	},
	{
		version: 2,
		sql: `
ALTER TABLE status ADD COLUMN updated_at INTEGER NOT NULL DEFAULT 0;
`,
	},
	{
		version: 3,
		sql: `
ALTER TABLE running ADD COLUMN hook_token TEXT NOT NULL DEFAULT '';
`,
	},
	{
		version: 4,
		sql: `
CREATE TABLE IF NOT EXISTS sessions (
  agent_id        TEXT PRIMARY KEY,
  name            TEXT NOT NULL,
  role            TEXT NOT NULL,
  project         TEXT NOT NULL,
  backend         TEXT NOT NULL,
  model           TEXT NOT NULL,
  interface       TEXT NOT NULL,
  grp             TEXT NOT NULL DEFAULT '',
  cwd             TEXT NOT NULL,
  system_prompt   TEXT NOT NULL,
  env_keys        TEXT NOT NULL DEFAULT '[]',
  last_session_id TEXT NOT NULL DEFAULT '',
  last_seq        INTEGER NOT NULL DEFAULT 0,
  last_context_pct REAL NOT NULL DEFAULT 0,
  created_at      TEXT NOT NULL,
  updated_at      TEXT NOT NULL,
  turn_count      INTEGER NOT NULL DEFAULT 0,
  event_count     INTEGER NOT NULL DEFAULT 0,
  files_touched   INTEGER NOT NULL DEFAULT 0,
  commands_run    INTEGER NOT NULL DEFAULT 0
);
CREATE INDEX IF NOT EXISTS idx_sessions_updated ON sessions(updated_at DESC);

CREATE TABLE IF NOT EXISTS tracked_files (
  agent_id     TEXT NOT NULL,
  path         TEXT NOT NULL,
  abs_path     TEXT NOT NULL,
  edit_count   INTEGER NOT NULL DEFAULT 0,
  first_seq    INTEGER NOT NULL,
  last_seq     INTEGER NOT NULL,
  first_ts     TEXT NOT NULL,
  last_ts      TEXT NOT NULL,
  has_diff     INTEGER NOT NULL DEFAULT 0,
  diff_refs    TEXT NOT NULL DEFAULT '[]',
  PRIMARY KEY (agent_id, path)
);
CREATE INDEX IF NOT EXISTS idx_files_agent_ts ON tracked_files(agent_id, last_ts DESC);

CREATE TABLE IF NOT EXISTS tracked_commands (
  agent_id     TEXT NOT NULL,
  seq          INTEGER NOT NULL,
  ts           TEXT NOT NULL,
  tool_call_id TEXT NOT NULL,
  command      TEXT NOT NULL,
  exit_status  TEXT NOT NULL DEFAULT 'in_progress',
  exit_error   TEXT NOT NULL DEFAULT '',
  PRIMARY KEY (agent_id, seq)
);
CREATE INDEX IF NOT EXISTS idx_commands_agent_seq ON tracked_commands(agent_id, seq DESC);
`,
	},
	{
		// Phase 5 messaging (techspec §4.1, §6.1). Replaces the Phase-0
		// placeholder messages table (different shape + TEXT message_id PK, and
		// no agent FK so a stopped agent's mail survives until the janitor — §4.3).
		version: 5,
		sql: `
DROP TABLE IF EXISTS messages;

CREATE TABLE messages (
  message_id     TEXT PRIMARY KEY,
  from_agent     TEXT NOT NULL,
  from_address   TEXT NOT NULL,
  from_name      TEXT NOT NULL,
  to_agent       TEXT NOT NULL,
  subject        TEXT NOT NULL DEFAULT '',
  body           TEXT NOT NULL,
  created_at     TEXT NOT NULL,
  read           INTEGER NOT NULL DEFAULT 0,
  read_at        TEXT,
  delivered_via  TEXT NOT NULL DEFAULT 'pending',
  in_reply_to    TEXT
);
CREATE INDEX IF NOT EXISTS idx_messages_to_unread  ON messages(to_agent, read);
CREATE INDEX IF NOT EXISTS idx_messages_created_at ON messages(created_at);

CREATE TABLE IF NOT EXISTS turn_budget (
  agent_id  TEXT NOT NULL,
  turn_id   TEXT NOT NULL,
  inbound   INTEGER NOT NULL DEFAULT 0,
  outbound  INTEGER NOT NULL DEFAULT 0,
  breached  INTEGER NOT NULL DEFAULT 0,
  PRIMARY KEY (agent_id, turn_id)
);
`,
	},
	{
		// Phase 6 terminal runtime (techspec §3.1 step 6): the running row records
		// which TerminalDriver backs the agent (xterm/tmux/iterm2) and any
		// driver-specific identifiers (e.g. iTerm2 window/tab/session ids, the
		// tmux session name). Empty for chat agents. driver_ids is a JSON object.
		version: 6,
		sql: `
ALTER TABLE running ADD COLUMN driver     TEXT NOT NULL DEFAULT '';
ALTER TABLE running ADD COLUMN driver_ids TEXT NOT NULL DEFAULT '{}';
`,
	},
	{
		// Freeze skip_permissions and add_dirs into the composed-config snapshot so
		// resume/switch reproduce the original launch composition instead of
		// re-reading the current role/project files (techspec §12.4 frozen-snapshot
		// rule; the master-PRD invariant that a running agent's spec is frozen and
		// edits affect future launches only). add_dirs is a JSON array of strings.
		// Pre-existing rows default to skip=0 (fail closed: never auto-approve) and
		// no extra dirs.
		version: 7,
		sql: `
ALTER TABLE sessions ADD COLUMN skip_permissions INTEGER NOT NULL DEFAULT 0;
ALTER TABLE sessions ADD COLUMN add_dirs         TEXT    NOT NULL DEFAULT '[]';
`,
	},
	{
		// Freeze the resolved configuration-federation launch object into the
		// session snapshot (Phase 7 techspec §2.5): a redacted, versioned JSON of
		// requested-vs-resolved model/effort/provider, the binding
		// backend/provider/profile, the source generation + fingerprints, and
		// whether native defaults were inherited. Resume reads this frozen
		// high-level object; an ACP-observed model is separate runtime state and
		// must never rewrite it. Pre-existing rows default to an empty object.
		version: 8,
		sql: `
ALTER TABLE sessions ADD COLUMN launch_config_json TEXT NOT NULL DEFAULT '{}';
`,
	},
	{
		// Replace the single whole-session FTS document with a metadata document
		// plus immutable transcript documents. The migration is capability-aware:
		// tagged builds create FTS5, while untagged builds keep the plain fallback.
		version: 9,
		apply:   ensureSessionsFTS,
	},
	{
		// Native pipeline control-plane state (TS-02.R17 / TS-09). Template JSON
		// remains in the config store; these tables own immutable run snapshots,
		// attempt lineage/reports, current named values, and idempotent starts.
		// Agent ids are deliberately logical references with no foreign key so
		// deleting a run cannot cascade into ordinary agents or transcripts.
		version: 10,
		sql: `
CREATE TABLE pipeline_runs (
  run_id                 TEXT PRIMARY KEY,
  template_id            TEXT NOT NULL,
  template_snapshot_json TEXT NOT NULL DEFAULT '{}',
  display_name           TEXT NOT NULL,
  project                TEXT NOT NULL,
  goal                   TEXT NOT NULL,
  inputs_json            TEXT NOT NULL DEFAULT '{}',
  assignments_json       TEXT NOT NULL DEFAULT '{}',
  state                  TEXT NOT NULL,
  revision               INTEGER NOT NULL DEFAULT 1,
  pending_action         TEXT NOT NULL DEFAULT '',
  current_stage_id       TEXT NOT NULL DEFAULT '',
  current_attempt_id     TEXT NOT NULL DEFAULT '',
  current_agent_id       TEXT NOT NULL DEFAULT '',
  attention_reason       TEXT NOT NULL DEFAULT '',
  final_outcome          TEXT NOT NULL DEFAULT '',
  created_at             TEXT NOT NULL,
  updated_at             TEXT NOT NULL
);
CREATE INDEX idx_pipeline_runs_state_updated ON pipeline_runs(state, updated_at DESC);
CREATE INDEX idx_pipeline_runs_project_state ON pipeline_runs(project, state);

CREATE TABLE pipeline_attempts (
  attempt_id          TEXT PRIMARY KEY,
  run_id              TEXT NOT NULL REFERENCES pipeline_runs(run_id) ON DELETE CASCADE,
  stage_id            TEXT NOT NULL,
  attempt_no          INTEGER NOT NULL,
  visit_no            INTEGER NOT NULL,
  parent_attempt_id   TEXT,
  agent_id            TEXT NOT NULL DEFAULT '',
  agent_generation    TEXT NOT NULL DEFAULT '',
  backend             TEXT NOT NULL,
  model               TEXT NOT NULL,
  state               TEXT NOT NULL,
  assignment_text     TEXT NOT NULL DEFAULT '',
  assignment_hash     TEXT NOT NULL DEFAULT '',
  assignment_version  INTEGER NOT NULL DEFAULT 1,
  report_outcome      TEXT NOT NULL DEFAULT '',
  report_summary      TEXT NOT NULL DEFAULT '',
  report_details      TEXT NOT NULL DEFAULT '',
  report_checks       TEXT NOT NULL DEFAULT '',
  report_outputs_json TEXT NOT NULL DEFAULT '{}',
  reported_at         TEXT,
  quiescent_at        TEXT,
  created_at          TEXT NOT NULL,
  updated_at          TEXT NOT NULL,
  UNIQUE(run_id, attempt_no)
);
CREATE INDEX idx_pipeline_attempts_run_attempt ON pipeline_attempts(run_id, attempt_no);
CREATE INDEX idx_pipeline_attempts_agent ON pipeline_attempts(agent_id, run_id);

CREATE TABLE pipeline_values (
  run_id            TEXT NOT NULL REFERENCES pipeline_runs(run_id) ON DELETE CASCADE,
  name              TEXT NOT NULL,
  value             TEXT NOT NULL,
  source_kind       TEXT NOT NULL,
  source_attempt_id TEXT NOT NULL DEFAULT '',
  updated_at        TEXT NOT NULL,
  PRIMARY KEY(run_id, name)
);

CREATE TABLE pipeline_requests (
  request_id   TEXT PRIMARY KEY,
  request_hash TEXT NOT NULL,
  run_id       TEXT NOT NULL REFERENCES pipeline_runs(run_id) ON DELETE CASCADE,
  created_at   TEXT NOT NULL
);
CREATE UNIQUE INDEX idx_pipeline_requests_run ON pipeline_requests(run_id);
`,
	},
	{
		// Project-first dashboard and grouped Archive. The archive bit belongs to
		// the durable agent identity, not a session snapshot or search projection.
		version: 11,
		sql: `
ALTER TABLE agents ADD COLUMN archived INTEGER NOT NULL DEFAULT 0;
CREATE INDEX idx_agents_project_archived ON agents(project, archived);
		`,
	},
	{
		// Effort is frozen at the lifecycle boundary. The agent identity reflects a
		// later switch, while sessions preserve the archived/resume choice.
		version: 12,
		sql: `
ALTER TABLE agents ADD COLUMN effort TEXT NOT NULL DEFAULT '';
ALTER TABLE sessions ADD COLUMN effort TEXT NOT NULL DEFAULT '';
`,
	},
	{
		// Each attempt owns its execution identity, so continuation never recovers
		// effort from a run assignment that could later gain reassignment support.
		version: 13,
		sql: `
ALTER TABLE pipeline_attempts ADD COLUMN effort TEXT NOT NULL DEFAULT '';
		`,
	},
	{
		// Chucky proposal tool calls must survive adapter transcript shapes and
		// be discoverable by a fresh Pipelines page before MCP reports success.
		version: 14,
		sql: `
CREATE TABLE pipeline_proposals (
  proposal_id  TEXT PRIMARY KEY,
  kind         TEXT NOT NULL,
  digest       TEXT NOT NULL,
  payload_json TEXT NOT NULL,
  created_at   TEXT NOT NULL
);
CREATE INDEX idx_pipeline_proposals_created ON pipeline_proposals(created_at DESC, proposal_id);
`,
	},
	{
		// A proposal is an offer, not a standing action: once its approved Save or
		// Start commits, the record must stop offering that approval. Existing rows
		// adopt '' and stay pending; retention bounds the never-approved rest.
		version: 15,
		sql: `
ALTER TABLE pipeline_proposals ADD COLUMN consumed_at TEXT NOT NULL DEFAULT '';
		`,
	},
	{
		// Explicit, payload-free mail activation (TS-02.R23). The backfill is an
		// apply function because legacy rows need one coalesced activation per
		// recipient, not one activation per message.
		version: 16,
		apply:   migrateActivations,
	},
	{
		// Pull-based context links (TS-02.R24). References are keyed only by an
		// immutable source locator; grants own presentation and authorization, and
		// personal hidden state is a separate row. Reference rows deliberately have
		// no foreign key to source agents, sessions, pipeline runs, or attempts, so
		// deleting a source leaves an honest tombstone rather than cascading or
		// aliasing the id. No backfill: nothing existed before this table.
		version: 17,
		apply:   migrateContextLinks,
	},
	{
		// Dependency-aware work (TS-10.R16). Tasks, arms, attachments, and the
		// shared result layer arrive together, plus the activation source id the
		// dependency kind keys its pending row on. Agent, pipeline-run, and
		// context-reference ids stay logical references without cascades, so this
		// plane can never delete work history or reach into another domain.
		version: 18,
		apply:   migrateTasks,
	},
	{
		// The run-detail delegated-agent projection reads only assigned,
		// agent-created work for one creator/generation window (TS-02.R26).
		// This is a read index only: it changes no task ownership or retention.
		version: 19,
		sql: `
CREATE INDEX idx_tasks_project_creator_created
  ON tasks(project, created_by_agent_id, created_by_generation, created_at DESC, task_id)
  WHERE created_by_kind = 'agent' AND assigned_agent_id IS NOT NULL;
`,
	},
	{
		// Chuck-owned Git worktree ownership (TS-02.R27, TS-12.R2). The row's
		// presence is the sole test of whether a checkout may ever be deleted, so
		// it lives in state.db rather than a hand-editable config file. `project`
		// is a logical, non-cascading reference like R25's task references:
		// archiving or deleting a project never removes it, only the explicit
		// consented deletion flow does.
		version: 20,
		sql: `
CREATE TABLE project_worktrees (
  project        TEXT PRIMARY KEY,
  repo_path      TEXT NOT NULL,
  branch         TEXT NOT NULL,
  checkout_path  TEXT NOT NULL,
  created_at     TEXT NOT NULL,
  setup_ok       INTEGER,
  setup_at       TEXT,
  setup_output   TEXT
);
`,
	},
	{
		// A launch-spec task may name the reasoning level its agent runs at
		// (FS-16.R27, TS-10 §3). Empty is the unrequested value, matching the
		// effort columns migration 12 and 13 added, so launch composition resolves
		// the level for a task exactly as it does for any other launch.
		version: 21,
		sql: `
ALTER TABLE tasks ADD COLUMN effort TEXT NOT NULL DEFAULT '';
`,
	},
	{
		// A person may reject an offer outright instead of waiting for retention to
		// age it out (FS-14.R49, TS-02.R29). Empty is the not-declined value, the
		// same convention consumed_at uses in migration 15, so existing rows adopt
		// it and stay exactly as pending as they are.
		version: 22,
		sql: `
ALTER TABLE pipeline_proposals ADD COLUMN declined_at TEXT NOT NULL DEFAULT '';
`,
	},
	{
		// Chat session configuration separates requested fast mode on durable work
		// from the applied value recorded on agent/session identity.
		version: 23,
		sql: `
ALTER TABLE agents ADD COLUMN fast INTEGER NOT NULL DEFAULT 0;
ALTER TABLE sessions ADD COLUMN fast INTEGER NOT NULL DEFAULT 0;
ALTER TABLE pipeline_attempts ADD COLUMN fast INTEGER NOT NULL DEFAULT 0;
ALTER TABLE tasks ADD COLUMN fast INTEGER NOT NULL DEFAULT 0;
`,
	},
	{
		// Whether the live session advertises fast mode is session-scoped, not
		// identity-scoped, so it lives on the running row and disappears with it
		// (FS-03.R46, INV §1). Pre-migration rows default to advertised: an
		// unobserved advertisement must fail open to today's behavior under
		// FS-09.R55, never to "this model does not offer fast mode".
		version: 24,
		sql: `
ALTER TABLE running ADD COLUMN fast_available INTEGER NOT NULL DEFAULT 1;
`,
	},
	{
		// Whether the live session's adapter advertises the ACP steering extension
		// is decided at that session's handshake, so it lives on the running row
		// beside fast_available and disappears with it (FS-03.R50, TS-02.R31).
		// Pre-migration rows default to NOT advertised — the opposite direction
		// from fast_available: an unobserved steering advertisement must fail
		// closed to "no Steer control" under FS-09.R26's explicit-capability rule,
		// never to a control that would fail at the adapter.
		version: 25,
		sql: `
ALTER TABLE running ADD COLUMN steering_available INTEGER NOT NULL DEFAULT 0;
`,
	},
	{
		// Durable mail delivery intent and restart-safe inline receipt state.
		version: 26,
		sql: `
ALTER TABLE messages ADD COLUMN wake INTEGER NOT NULL DEFAULT 1;
ALTER TABLE messages ADD COLUMN inline_delivery_turn_key TEXT;
ALTER TABLE turn_budget ADD COLUMN delivery_turn_key TEXT NOT NULL DEFAULT '';
ALTER TABLE turn_budget ADD COLUMN inline_message_ids TEXT NOT NULL DEFAULT '[]';
`,
	},
	{
		// Task-backed pipeline v2. These rows deliberately augment rather than
		// reinterpret the v1 attempt history: the authorized reset can remove the
		// old execution records without touching ordinary task history.
		version: 27,
		sql: `
CREATE TABLE task_lineage (
  task_id TEXT PRIMARY KEY,
  parent_task_id TEXT NOT NULL DEFAULT '',
  pipeline_run_id TEXT NOT NULL DEFAULT '',
  pipeline_stage_id TEXT NOT NULL DEFAULT '',
  creation_attempt_id TEXT NOT NULL DEFAULT '',
  created_at TEXT NOT NULL
);
CREATE INDEX idx_task_lineage_run_stage ON task_lineage(pipeline_run_id, pipeline_stage_id, task_id);
CREATE INDEX idx_task_lineage_parent ON task_lineage(parent_task_id, task_id);

CREATE TABLE pipeline_stage_tasks (
  run_id TEXT NOT NULL,
  stage_index INTEGER NOT NULL,
  attempt_number INTEGER NOT NULL,
  stage_id TEXT NOT NULL,
  task_id TEXT NOT NULL UNIQUE REFERENCES tasks(task_id),
  standing_agent_id TEXT NOT NULL DEFAULT '',
  coordinator_task_id TEXT NOT NULL DEFAULT '',
  assignment_digest TEXT NOT NULL DEFAULT '',
  state TEXT NOT NULL DEFAULT 'open',
  closure_revision INTEGER NOT NULL DEFAULT 0,
  created_at TEXT NOT NULL,
  closed_at TEXT,
  PRIMARY KEY (run_id, stage_index, attempt_number)
);
CREATE UNIQUE INDEX idx_pipeline_stage_tasks_current
  ON pipeline_stage_tasks(run_id, stage_index) WHERE state = 'open';
CREATE INDEX idx_pipeline_stage_tasks_task ON pipeline_stage_tasks(task_id);

CREATE TABLE task_result_outputs (
  task_id TEXT NOT NULL,
  name TEXT NOT NULL,
  value TEXT NOT NULL,
  PRIMARY KEY(task_id, name)
);
`,
	},
	{
		// A wait keeps the task assignment while releasing only the runtime.
		// Watches are durable so completion cannot be lost between a tool call and
		// a later turn-end or a server restart (TS-10.R27-R30).
		version: 28,
		sql: `
ALTER TABLE tasks ADD COLUMN execution_handle TEXT NOT NULL DEFAULT '';
ALTER TABLE tasks ADD COLUMN continuation_pending INTEGER NOT NULL DEFAULT 0;
ALTER TABLE tasks ADD COLUMN pending_yield INTEGER NOT NULL DEFAULT 0;
ALTER TABLE tasks ADD COLUMN wait_version INTEGER NOT NULL DEFAULT 0;
ALTER TABLE tasks ADD COLUMN resume_needed INTEGER NOT NULL DEFAULT 0;
DROP INDEX idx_tasks_active_assignee;
CREATE UNIQUE INDEX idx_tasks_active_assignee
  ON tasks(assigned_agent_id)
  WHERE assigned_agent_id IS NOT NULL
    AND (state IN ('starting', 'running', 'waiting') OR continuation_pending = 1);
CREATE TABLE task_waits (
  waiting_task_id TEXT NOT NULL REFERENCES tasks(task_id) ON DELETE CASCADE,
  wait_version INTEGER NOT NULL,
  source_task_id TEXT NOT NULL,
  after_revision INTEGER NOT NULL,
  PRIMARY KEY(waiting_task_id, wait_version, source_task_id)
);
CREATE INDEX idx_task_waits_source ON task_waits(source_task_id, waiting_task_id);
`,
	},
	{
		// The stage association carries the frozen output contract so result
		// acceptance remains state-authoritative without decoding config templates.
		version: 29,
		sql: `
ALTER TABLE pipeline_stage_tasks ADD COLUMN output_values_json TEXT NOT NULL DEFAULT '{}';
`,
	},
	{
		// Cleanup is a durable intent. Retries are reconciliation effects, not
		// execution attempts, so their backoff survives a restart (TS-10.R35).
		version: 30,
		sql: `
ALTER TABLE tasks ADD COLUMN cleanup_phase TEXT NOT NULL DEFAULT '';
ALTER TABLE tasks ADD COLUMN cleanup_effect_key TEXT NOT NULL DEFAULT '';
ALTER TABLE tasks ADD COLUMN cleanup_failure_count INTEGER NOT NULL DEFAULT 0;
ALTER TABLE tasks ADD COLUMN cleanup_first_failure_at TEXT;
ALTER TABLE tasks ADD COLUMN cleanup_next_retry_at TEXT;
ALTER TABLE tasks ADD COLUMN cleanup_last_error TEXT NOT NULL DEFAULT '';
CREATE INDEX idx_tasks_cleanup_due
  ON tasks(cleanup_next_retry_at, task_id)
  WHERE pending_release = 1 OR pending_yield = 1;
`,
	},
	{
		// Checkpoint the authorized v1 pipeline reset. A restart can safely resume
		// the targeted cleanup without touching task-backed v2 runs.
		version: 31,
		sql:     `CREATE TABLE pipeline_legacy_reset (id INTEGER PRIMARY KEY CHECK (id = 1), state TEXT NOT NULL, updated_at TEXT NOT NULL);`,
	},
	{
		// The guarded turn identifies the borrowed conversation operation a task
		// may cancel; unsafe cleanup waits for an explicit repair (TS-10.R32/R35).
		version: 32,
		sql: `
ALTER TABLE tasks ADD COLUMN execution_turn TEXT NOT NULL DEFAULT '';
ALTER TABLE tasks ADD COLUMN cleanup_unsafe INTEGER NOT NULL DEFAULT 0;
`,
	},
	{
		// Native session capabilities and fork lineage stay on the session
		// snapshot. The source link is informational, not a cascading key
		// (TS-02.R35).
		version: 33,
		sql: `
ALTER TABLE sessions ADD COLUMN runtime_capabilities_json TEXT NOT NULL DEFAULT '{}';
ALTER TABLE sessions ADD COLUMN forked_from_agent_id TEXT;
ALTER TABLE sessions ADD COLUMN forked_from_seq INTEGER;
`,
	},
	{
		// Paired phones. Only the credential's hash is stored; revoke and unpair
		// hard-delete the row (TS-02.R37, TS-13.R7).
		version: 34,
		sql: `
CREATE TABLE remote_devices (
  id             TEXT PRIMARY KEY,
  name           TEXT NOT NULL,
  token_hash     TEXT NOT NULL UNIQUE,
  node_stable_id TEXT NOT NULL,
  node_login     TEXT NOT NULL DEFAULT '',
  paired_at      TEXT NOT NULL,
  last_seen_at   TEXT NOT NULL,
  push_endpoint  TEXT,
  push_p256dh    TEXT,
  push_auth      TEXT,
  push_enabled   INTEGER NOT NULL DEFAULT 0,
  push_state     TEXT NOT NULL DEFAULT 'active'
);
`,
	},
	{
		// The exact context pair beside the existing percentage. NULL means raw
		// counts are unknown, never zero; context_pct keeps its meaning
		// (TS-02.R39).
		version: 35,
		sql: `
ALTER TABLE status ADD COLUMN context_used INTEGER;
ALTER TABLE status ADD COLUMN context_size INTEGER;
ALTER TABLE sessions ADD COLUMN last_context_used INTEGER;
ALTER TABLE sessions ADD COLUMN last_context_size INTEGER;
`,
	},
	{
		// Think Tank rooms: SQLite-owned discussion authority with no
		// agent/project foreign keys, so history outlives both (TS-14.R1, R12).
		version: 36,
		apply:   migrateThinkTanks,
	},
	{
		version: 37,
		sql:     `ALTER TABLE think_tanks ADD COLUMN create_intent TEXT NOT NULL DEFAULT '';`,
	},
	{
		// A running byte total keeps the per-attempt activity cap O(1) per
		// record (TS-14.R17); the room index serves detail reads and room
		// deletion. Attempts running at upgrade are fenced by recovery.
		version: 38,
		sql: `
ALTER TABLE think_tank_attempts ADD COLUMN activity_bytes INTEGER NOT NULL DEFAULT 0;
CREATE INDEX idx_think_tank_attempts_room ON think_tank_attempts(room_id);
`,
	},
	{
		// A short fixed room title beside the goal; existing rooms get a
		// goal-derived fallback with no goal/history rewrite (TS-14.R22).
		version: 39,
		apply:   migrateThinkTankTitles,
	},
	{
		// Room-owned receipts for live ceiling increases, kept apart from
		// shared message inputs: a budget change is not a contribution
		// (TS-14.R24).
		version: 40,
		sql: `
CREATE TABLE think_tank_limit_commands (
  room_id    TEXT NOT NULL REFERENCES think_tanks(room_id) ON DELETE CASCADE,
  command_id TEXT NOT NULL,
  agent_id   TEXT NOT NULL,
  expected   INTEGER NOT NULL,
  turn_limit INTEGER NOT NULL,
  created_at TEXT NOT NULL,
  PRIMARY KEY(room_id, command_id)
);
`,
	},
	{
		// Judge synthesis results owned by the judge's agent history, not the
		// room, so room deletion retains them (TS-14.R26).
		version: 41,
		apply:   migrateThinkTankResults,
	},
	{
		// Independent openings run concurrently: one running non-opening
		// attempt per room, and one running room attempt per agent across
		// rooms (TS-14.R23). State guards keep openings and other turns apart.
		version: 42,
		sql: `
DROP INDEX idx_think_tank_one_running;
CREATE UNIQUE INDEX idx_think_tank_one_running ON think_tank_attempts(room_id) WHERE state = 'running' AND turn != 'opening';
CREATE UNIQUE INDEX idx_think_tank_agent_running ON think_tank_attempts(agent_id) WHERE state = 'running';
`,
	},
	{
		// Membership lookup for a participant or judge's own rooms
		// (TS-14.R27).
		version: 43,
		sql:     `CREATE INDEX idx_think_tank_members_agent ON think_tank_members(agent_id);`,
	},
	{
		// An opening retry's command id binds to the attempt it retried, so
		// replay is exact and reuse for another attempt refuses (TS-14.R23).
		version: 44,
		sql: `
ALTER TABLE think_tank_attempts ADD COLUMN retry_command_id TEXT NOT NULL DEFAULT '';
CREATE UNIQUE INDEX idx_think_tank_retry_command ON think_tank_attempts(room_id, retry_command_id) WHERE retry_command_id != '';
`,
	},
	{
		// Think Tank pipeline stages: one stage task/result authority bound to
		// exactly one room, the room's trusted pipeline origin and its durable
		// stage context, and the accepted synthesis entry's provenance
		// (TS-09.R52/R53/R56, TS-14.R19). Forward-only; existing rows keep
		// ordinary agent execution and standalone origin.
		version: 45,
		sql: `
ALTER TABLE pipeline_stage_tasks ADD COLUMN execution_kind TEXT NOT NULL DEFAULT 'agent';
ALTER TABLE pipeline_stage_tasks ADD COLUMN room_id TEXT NOT NULL DEFAULT '';
ALTER TABLE pipeline_stage_tasks ADD COLUMN source_entry_seq INTEGER NOT NULL DEFAULT 0;
CREATE UNIQUE INDEX idx_pipeline_stage_tasks_room ON pipeline_stage_tasks(room_id) WHERE room_id != '';
ALTER TABLE think_tanks ADD COLUMN pipeline_run_id TEXT NOT NULL DEFAULT '';
ALTER TABLE think_tanks ADD COLUMN pipeline_stage_id TEXT NOT NULL DEFAULT '';
ALTER TABLE think_tanks ADD COLUMN pipeline_task_id TEXT NOT NULL DEFAULT '';
ALTER TABLE think_tanks ADD COLUMN stage_context TEXT NOT NULL DEFAULT '';
CREATE INDEX idx_think_tanks_pipeline_run ON think_tanks(pipeline_run_id) WHERE pipeline_run_id != '';
		`,
	},
	{
		// Think Tank output acceptance is a durable recovery obligation. Keep the
		// published source and automatic retry budget on the stage authority so a
		// restart cannot reset bounded recovery (FS-14.R86, TS-09.R53).
		version: 46,
		sql: `
ALTER TABLE pipeline_stage_tasks ADD COLUMN acceptance_entry_seq INTEGER NOT NULL DEFAULT 0;
ALTER TABLE pipeline_stage_tasks ADD COLUMN acceptance_attempts INTEGER NOT NULL DEFAULT 0;
`,
	},
	{
		// A stopped pipeline room may still own a newly launched idle agent.
		// Retain the launch generation so cleanup cannot stop a later private one.
		version: 47,
		sql: `
ALTER TABLE think_tank_members ADD COLUMN launch_generation TEXT NOT NULL DEFAULT '';
ALTER TABLE think_tank_members ADD COLUMN stop_teardown INTEGER NOT NULL DEFAULT 0;
ALTER TABLE running ADD COLUMN generation TEXT NOT NULL DEFAULT '';
`,
	},
	{
		// Freeze the resolved awareness choice. Legacy rows retain the enabled
		// default and the CHECK keeps this field boolean (TS-02.R44).
		version: 48,
		sql:     `ALTER TABLE sessions ADD COLUMN chuck_aware INTEGER NOT NULL DEFAULT 1 CHECK (chuck_aware IN (0, 1));`,
	},
	{
		// One bounded current quota-recovery episode per conversation. Owner
		// references point at existing work; they do not duplicate authority or
		// payload. Agent deletion owns the retention boundary (TS-02.R45).
		version: 49,
		sql: `
CREATE TABLE quota_intents (
  agent_id TEXT PRIMARY KEY REFERENCES agents(agent_id) ON DELETE CASCADE,
  episode_id TEXT NOT NULL,
  revision INTEGER NOT NULL CHECK (revision > 0),
  source_generation TEXT NOT NULL,
  executing_turn TEXT NOT NULL,
  owner_json TEXT NOT NULL CHECK (length(CAST(owner_json AS BLOB)) <= 1024),
  observed_at TEXT NOT NULL,
  reset_at TEXT,
  due_at TEXT,
  state TEXT NOT NULL CHECK (state IN ('disabled','unknown_reset','scheduled','deferred','claimed','continued','cancelled','needs_attention')),
  reason_code TEXT NOT NULL DEFAULT '' CHECK (reason_code IN ('','busy','capacity','store_failure','owner_unavailable','project_ineligible','archived','provider_start_failed','uncertain_delivery','non_quota_failure','invalid_owner')),
  attempt_token TEXT NOT NULL DEFAULT '',
  provider_started INTEGER NOT NULL DEFAULT 0 CHECK (provider_started IN (0, 1)),
  continued_generation TEXT NOT NULL DEFAULT '',
  continued_turn TEXT NOT NULL DEFAULT '',
  notice_key TEXT NOT NULL DEFAULT '',
  notice_confirmed INTEGER NOT NULL DEFAULT 0 CHECK (notice_confirmed IN (0, 1)),
  success_confirmed INTEGER NOT NULL DEFAULT 0 CHECK (success_confirmed IN (0, 1)),
  manual_generation TEXT NOT NULL DEFAULT '',
  manual_turn TEXT NOT NULL DEFAULT '',
  updated_at TEXT NOT NULL
);
		CREATE INDEX idx_quota_intents_due ON quota_intents(due_at, agent_id)
  WHERE state IN ('scheduled','deferred') AND due_at IS NOT NULL;
`,
	},
	{
		version: 50,
		sql: `CREATE TABLE attachment_receipts (
 agent_id TEXT NOT NULL REFERENCES agents(agent_id) ON DELETE CASCADE,
 request_id TEXT NOT NULL,
 payload_hash TEXT NOT NULL,
 message_json TEXT NOT NULL CHECK(length(CAST(message_json AS BLOB)) <= 65536),
 action TEXT NOT NULL CHECK(action IN ('prompt','steer')),
 delivery TEXT NOT NULL CHECK(delivery IN ('held','submitted','released','failed','unknown')),
 outcome TEXT NOT NULL DEFAULT '',
 dismissed INTEGER NOT NULL DEFAULT 0 CHECK(dismissed IN (0,1)),
 updated_at TEXT NOT NULL,
 PRIMARY KEY(agent_id,request_id)
);
CREATE INDEX idx_attachment_recovery ON attachment_receipts(agent_id,updated_at)
 WHERE delivery = 'released' AND dismissed = 0;`,
	},
	{
		// Preserve checkpoint-50 databases. Prepared means no provider frame has
		// been released, so restart may offer explicit recovery safely; unknown
		// after submission remains ambiguous and cannot be redelivered.
		version: 51,
		apply:   migrateAttachmentReceipts,
	},
	{
		version: 52,
		sql: `ALTER TABLE sessions ADD COLUMN history_primer TEXT NOT NULL DEFAULT ''
CHECK(length(CAST(history_primer AS BLOB)) <= 32000);`,
	},
	{
		// Room-owned goal attachments and judge-only synthesis instructions
		// (FS-21.R54–R55, TS-14.R29).
		version: 53,
		sql: `ALTER TABLE think_tanks ADD COLUMN judge_instructions TEXT NOT NULL DEFAULT '';
ALTER TABLE think_tanks ADD COLUMN attachments TEXT NOT NULL DEFAULT '[]';`,
	},
	{
		// Quiet quota checks extend the single recovery row (TS-02.R50).
		version: 54,
		apply:   migrateQuotaChecks,
	},
	{
		// A launch-spec task names the dashboard group of the agent it starts
		// (FS-16.R50). Empty is ungrouped, so existing rows launch as before.
		version: 55,
		sql:     `ALTER TABLE tasks ADD COLUMN group_name TEXT NOT NULL DEFAULT '';`,
	},
	{
		// Running rows carry the owned process's kernel birth time (unix
		// microseconds) so orphan control can prove identity (TS-02.R54).
		// Existing rows stay 0: unknown proof, never backfilled.
		version: 56,
		sql:     `ALTER TABLE running ADD COLUMN process_birth_us INTEGER NOT NULL DEFAULT 0;`,
	},
	{
		// Conversation history health lives outside the transcript it
		// describes, so a failing log stays diagnosable after restart
		// (TS-02.R52). It is keyed by agent alone: the open-writer marker
		// must be recordable before a new agent's sessions row exists. No
		// row is legacy unknown, never assumed healthy.
		version: 57,
		sql: `CREATE TABLE conversation_health (
  agent_id TEXT PRIMARY KEY,
  state TEXT NOT NULL CHECK (state IN ('ok', 'degraded')),
  reason TEXT NOT NULL DEFAULT '' CHECK (length(reason) <= 64),
  reserved_seq INTEGER NOT NULL DEFAULT 0,
  open_writer INTEGER NOT NULL DEFAULT 0 CHECK (open_writer IN (0, 1)),
  updated_at TEXT NOT NULL
);`,
	},
	{
		// A session's frozen effective native selection (TS-02.R53). NULL is
		// a legacy row whose selection is derived only from unambiguous
		// frozen evidence, never from the current catalogue.
		version: 58,
		sql:     `ALTER TABLE sessions ADD COLUMN execution_contract_json TEXT;`,
	},
	{
		// Annotation command receipts retain one canonical source event and its
		// SQLite delivery effect so identical retries are harmless (TS-02.R55).
		version: 59,
		sql: `CREATE TABLE annotation_receipts (
 source_agent_id TEXT NOT NULL REFERENCES agents(agent_id) ON DELETE CASCADE,
 command_id TEXT NOT NULL,
 payload_hash TEXT NOT NULL,
 target_kind TEXT NOT NULL CHECK(target_kind IN ('self','agent')),
 target_agent_id TEXT NOT NULL,
 source_seq INTEGER NOT NULL DEFAULT 0,
 effect_id TEXT NOT NULL DEFAULT '',
 state TEXT NOT NULL CHECK(state IN ('prepared','recorded','accepted','rejected','unknown')),
 updated_at TEXT NOT NULL,
 PRIMARY KEY(source_agent_id, command_id)
);
CREATE INDEX idx_annotation_receipts_effect ON annotation_receipts(effect_id)
 WHERE effect_id != '';`,
	},
	{
		version: 60,
		apply:   addPipelineControllerFields,
	},
	{
		// Timed arms and recurring schedules (TS-10.R54–R60). Existing rows keep
		// their shapes; the new columns default to "no time, not late, not
		// scheduled".
		version: 61,
		apply:   addTimedStarts,
	},
	{
		// The pending occurrence's calendar date and rule time, so a restart
		// in another zone recomputes its instant (TS-10.R56). Existing rows
		// are named from next_due_at on their first pass.
		version: 62,
		apply:   addScheduleNextDueWall,
	},
	{
		// The current runtime generation's running background-task count, a
		// live projection beside the durable lifecycle events (TS-02.R59).
		version: 63,
		apply:   addStatusBackgroundRunning,
	},
	{
		// Run-owned pipeline workspaces and the session's frozen workspace
		// identity (TS-12.R12/R14). Project and run references are logical so
		// deleting either retains the checkout record.
		version: 64,
		apply:   addPipelineWorkspaces,
	},
	{
		// A person's input accepted for an assignment that must resume first.
		// The receipt stays 'prepared' and names the task whose continuation
		// carries it; empty means an ordinary receipt (TS-09.R69, TS-10.R29).
		version: 65,
		sql:     `ALTER TABLE attachment_receipts ADD COLUMN assignment_task_id TEXT NOT NULL DEFAULT '';`,
	},
	{
		// Chronological stage visits separate the run cursor from template
		// order, so a revisit is a new visit rather than a lower stage index
		// (TS-09.R67). Existing visits are numbered in their stage/attempt
		// order and each run records its current task; no identity changes.
		version: 66,
		apply:   addPipelineVisits,
	},
	{
		// The owner's decision travels with its immutable stage result; an
		// approval is recorded per visit; the run keeps its recovery allowance
		// accounting (TS-09.R66/R68/R70).
		version: 67,
		apply:   addPipelineDecisions,
	},
	{
		// A room's synthesis is handed to a decision-only owner visit that names
		// its source result, and every activation freezes its selected inputs'
		// source references (TS-09.R66/R67).
		version: 68,
		apply:   addPipelineVisitProvenance,
	},
	{
		// Queued input moved to an assignment's new owner keeps the conversation
		// that accepted it: its replay identity and its attachment bytes'
		// owner survive restart (TS-09.R69).
		version: 69,
		sql:     `ALTER TABLE attachment_receipts ADD COLUMN source_agent_id TEXT NOT NULL DEFAULT '';`,
	},
	{
		version: 70,
		sql: `CREATE TABLE session_search_spans (
 agent_id TEXT NOT NULL,
 document_id TEXT NOT NULL,
 version INTEGER NOT NULL,
 content_sha256 TEXT NOT NULL,
 spans_json TEXT NOT NULL CHECK(length(CAST(spans_json AS BLOB)) <= 8388608),
 PRIMARY KEY(agent_id, document_id)
);`,
	},
	{
		// Optional room-specific participant instructions (FS-21.R63,
		// TS-14.R32). Legacy and pipeline rows keep the empty default.
		version: 71,
		sql:     `ALTER TABLE think_tank_members ADD COLUMN instructions TEXT NOT NULL DEFAULT '';`,
	},
	{
		// Project-independent Think Tank setup templates (FS-21.R60–R61,
		// TS-14.R30), outside room, agent and project lifecycles.
		version: 72,
		apply:   migrateThinkTankTemplates,
	},
	{
		// Templates store their payload version, and replay identity is a
		// fingerprint that keeps source room/agent ids out of the row
		// (TS-14.R30–R31).
		version: 73,
		apply:   migrateThinkTankTemplateIdentity,
	},
	{
		// Snapshot-sourced resets (TS-02.R65, TS-04.R111): only the
		// reset_source check widens; existing rows are copied unchanged.
		version: 74,
		apply:   migrateQuotaSnapshotResetSource,
	},
	{
		version: 75,
		apply:   addPipelineRecoverySweep,
	},
	{
		version: 76,
		apply:   addPipelineInputOrigin,
	},
	{
		version: 77,
		apply:   addConversationTurn,
	},
	{
		version: 78,
		apply:   migrateTaskCommitment,
	},
	{
		version: 79,
		sql: `ALTER TABLE attachment_receipts ADD COLUMN recovery_attempt_id TEXT NOT NULL DEFAULT '';
ALTER TABLE attachment_receipts ADD COLUMN recovery_attempt_hash TEXT NOT NULL DEFAULT ''`,
	},
	{
		// Last-message Edit transitions (TS-02.R69): additive; existing
		// conversations have no row and read as revision zero.
		version: 80,
		sql: `CREATE TABLE edit_transitions (
 agent_id TEXT NOT NULL REFERENCES agents(agent_id) ON DELETE CASCADE,
 request_id TEXT NOT NULL,
 payload_hash TEXT NOT NULL,
 message_json TEXT NOT NULL CHECK(length(CAST(message_json AS BLOB)) <= 65536),
 message_seq INTEGER NOT NULL,
 expected_revision INTEGER NOT NULL,
 revision INTEGER NOT NULL DEFAULT 0,
 replaces_from INTEGER NOT NULL DEFAULT 0,
 replaces_through INTEGER NOT NULL DEFAULT 0,
 old_session TEXT NOT NULL DEFAULT '',
 candidate_session TEXT NOT NULL DEFAULT '',
 phase TEXT NOT NULL CHECK(phase IN ('preparing','committing','committed','aborted')),
 dispatched INTEGER NOT NULL DEFAULT 0 CHECK(dispatched IN (0,1)),
 reason TEXT NOT NULL DEFAULT '' CHECK(length(reason) <= 1024),
 created_at TEXT NOT NULL,
 updated_at TEXT NOT NULL,
 PRIMARY KEY(agent_id,request_id)
);
CREATE UNIQUE INDEX idx_edit_transitions_open ON edit_transitions(agent_id)
 WHERE phase IN ('preparing','committing') OR (phase = 'committed' AND dispatched = 0);`,
	},
	{
		// The assignment a claimed queued receipt came from, kept until the
		// receipt is submitted so the prompt snapshot lists it while its turn
		// prepares (FS-03.R48/R118, QUEUED-TAIL-1). Additive.
		version: 81,
		sql:     `ALTER TABLE attachment_receipts ADD COLUMN claimed_task_id TEXT NOT NULL DEFAULT '';`,
	},
	{
		// An aborted edit's replacement stays offered for recovery until the
		// person acknowledges it (FS-01.R61, EDIT-REVIEW-8). Existing aborted
		// edits predate the offer and are treated as acknowledged.
		version: 82,
		sql: `ALTER TABLE edit_transitions ADD COLUMN acknowledged INTEGER NOT NULL DEFAULT 0 CHECK(acknowledged IN (0,1));
UPDATE edit_transitions SET acknowledged = 1 WHERE phase = 'aborted';`,
	},
	{
		// Exact person input interrupted by quota names its recovery chain, so
		// that chain's successful continuation settles only that input
		// (FS-01.R42, QUOTA-RECOVERY-OFFER-1). Additive; existing rows are unbound.
		version: 83,
		sql:     `ALTER TABLE attachment_receipts ADD COLUMN quota_chain_id TEXT NOT NULL DEFAULT '';`,
	},
	{
		// Session recency is fixed-width UTC milliseconds so whole-second
		// metadata and millisecond events order chronologically
		// (FS-05.R25/R36, ARCH-POST027-6). Unparseable values are kept.
		version: 84,
		sql: `UPDATE sessions SET updated_at = strftime('%Y-%m-%dT%H:%M:%fZ', updated_at)
 WHERE strftime('%Y-%m-%dT%H:%M:%fZ', updated_at) IS NOT NULL
   AND updated_at <> strftime('%Y-%m-%dT%H:%M:%fZ', updated_at);`,
	},
	{
		// Turn cursors and the rewinding edit phase (TS-02.R72). Additive:
		// existing turns have no cursor and existing edits keep their phases.
		// SQLite cannot widen a CHECK in place, so the edit table is copied
		// into the widened definition.
		version: 85,
		sql: `CREATE TABLE turn_cursors (
 agent_id TEXT NOT NULL REFERENCES agents(agent_id) ON DELETE CASCADE,
 prompt_seq INTEGER NOT NULL CHECK(prompt_seq > 0),
 cursor_id TEXT NOT NULL CHECK(length(CAST(cursor_id AS BLOB)) BETWEEN 1 AND 256),
 fork INTEGER NOT NULL DEFAULT 0 CHECK(fork IN (0,1)),
 rewind INTEGER NOT NULL DEFAULT 0 CHECK(rewind IN (0,1)),
 session_id TEXT NOT NULL,
 updated_at TEXT NOT NULL,
 PRIMARY KEY(agent_id,prompt_seq)
);
CREATE TABLE edit_transitions_v85 (
 agent_id TEXT NOT NULL REFERENCES agents(agent_id) ON DELETE CASCADE,
 request_id TEXT NOT NULL,
 payload_hash TEXT NOT NULL,
 message_json TEXT NOT NULL CHECK(length(CAST(message_json AS BLOB)) <= 65536),
 message_seq INTEGER NOT NULL,
 expected_revision INTEGER NOT NULL,
 revision INTEGER NOT NULL DEFAULT 0,
 replaces_from INTEGER NOT NULL DEFAULT 0,
 replaces_through INTEGER NOT NULL DEFAULT 0,
 old_session TEXT NOT NULL DEFAULT '',
 candidate_session TEXT NOT NULL DEFAULT '',
 phase TEXT NOT NULL CHECK(phase IN ('preparing','rewinding','committing','committed','aborted')),
 dispatched INTEGER NOT NULL DEFAULT 0 CHECK(dispatched IN (0,1)),
 reason TEXT NOT NULL DEFAULT '' CHECK(length(reason) <= 1024),
 created_at TEXT NOT NULL,
 updated_at TEXT NOT NULL,
 acknowledged INTEGER NOT NULL DEFAULT 0 CHECK(acknowledged IN (0,1)),
 rewind_cursor TEXT NOT NULL DEFAULT '' CHECK(length(CAST(rewind_cursor AS BLOB)) <= 256),
 PRIMARY KEY(agent_id,request_id)
);
INSERT INTO edit_transitions_v85 (agent_id, request_id, payload_hash, message_json, message_seq, expected_revision, revision,
 replaces_from, replaces_through, old_session, candidate_session, phase, dispatched, reason, created_at, updated_at, acknowledged)
 SELECT agent_id, request_id, payload_hash, message_json, message_seq, expected_revision, revision,
 replaces_from, replaces_through, old_session, candidate_session, phase, dispatched, reason, created_at, updated_at, acknowledged
 FROM edit_transitions;
DROP TABLE edit_transitions;
ALTER TABLE edit_transitions_v85 RENAME TO edit_transitions;
CREATE UNIQUE INDEX idx_edit_transitions_open ON edit_transitions(agent_id)
 WHERE phase IN ('preparing','rewinding','committing') OR (phase = 'committed' AND dispatched = 0);`,
	},
	{
		// Follow-ups (TS-16.R1–R8). Retained project records: no foreign key
		// to agents or project definitions, so stop, archive, agent deletion
		// and project removal never cascade into them.
		version: 86,
		sql: `CREATE TABLE follow_up_collections (
 collection_id TEXT PRIMARY KEY,
 project_slug TEXT NOT NULL,
 token TEXT NOT NULL UNIQUE,
 title TEXT NOT NULL DEFAULT '',
 created_at TEXT NOT NULL
);
CREATE INDEX idx_follow_up_collections_slug ON follow_up_collections(project_slug, created_at);
CREATE TABLE follow_up_origins (
 agent_id TEXT PRIMARY KEY,
 collection_id TEXT NOT NULL REFERENCES follow_up_collections(collection_id),
 bound_at TEXT NOT NULL
);
CREATE TABLE follow_ups (
 item_id TEXT PRIMARY KEY,
 collection_id TEXT NOT NULL REFERENCES follow_up_collections(collection_id),
 origin_agent_id TEXT NOT NULL,
 origin_name TEXT NOT NULL DEFAULT '',
 origin_session TEXT NOT NULL DEFAULT '',
 revision INTEGER NOT NULL CHECK(revision > 0),
 status TEXT NOT NULL CHECK(status IN ('open','resolved')),
 title TEXT NOT NULL DEFAULT '' CHECK(length(CAST(title AS BLOB)) <= 1024),
 description TEXT NOT NULL DEFAULT '' CHECK(length(CAST(description AS BLOB)) <= 32768),
 capture_selection TEXT NOT NULL DEFAULT '' CHECK(length(CAST(capture_selection AS BLOB)) <= 65536),
 capture_instruction TEXT NOT NULL DEFAULT '' CHECK(length(CAST(capture_instruction AS BLOB)) <= 16384),
 capture_input TEXT NOT NULL DEFAULT '' CHECK(length(CAST(capture_input AS BLOB)) <= 16384),
 created_by TEXT NOT NULL,
 created_at TEXT NOT NULL,
 updated_at TEXT NOT NULL,
 gen_state TEXT NOT NULL DEFAULT 'none' CHECK(gen_state IN ('none','pending','running','failed','completed','superseded','interrupted')),
 gen_attempt TEXT NOT NULL DEFAULT '',
 gen_expected_revision INTEGER NOT NULL DEFAULT 0,
 gen_error TEXT NOT NULL DEFAULT '' CHECK(length(CAST(gen_error AS BLOB)) <= 1024),
 gen_route TEXT NOT NULL DEFAULT '',
 gen_session TEXT NOT NULL DEFAULT '',
 gen_updated_at TEXT NOT NULL DEFAULT ''
);
CREATE INDEX idx_follow_ups_collection ON follow_ups(collection_id, status, created_at, item_id);
CREATE INDEX idx_follow_ups_gen ON follow_ups(gen_state) WHERE gen_state IN ('pending','running');
CREATE TABLE follow_up_sources (
 source_id TEXT PRIMARY KEY,
 item_id TEXT NOT NULL REFERENCES follow_ups(item_id),
 ordinal INTEGER NOT NULL,
 label TEXT NOT NULL DEFAULT '' CHECK(length(CAST(label AS BLOB)) <= 512),
 kind TEXT NOT NULL CHECK(kind IN ('passage','file','annotation','conversation')),
 excerpt TEXT NOT NULL DEFAULT '' CHECK(length(CAST(excerpt AS BLOB)) <= 65536),
 agent_id TEXT NOT NULL DEFAULT '',
 seq_from INTEGER NOT NULL DEFAULT 0,
 seq_to INTEGER NOT NULL DEFAULT 0,
 path TEXT NOT NULL DEFAULT '',
 line_from INTEGER NOT NULL DEFAULT 0,
 line_to INTEGER NOT NULL DEFAULT 0,
 created_at TEXT NOT NULL,
 UNIQUE(item_id, ordinal)
);
CREATE TABLE follow_up_receipts (
 caller TEXT NOT NULL,
 collection_id TEXT NOT NULL,
 op TEXT NOT NULL,
 request_id TEXT NOT NULL CHECK(length(CAST(request_id AS BLOB)) BETWEEN 1 AND 128),
 payload_hash TEXT NOT NULL,
 item_id TEXT NOT NULL,
 revision INTEGER NOT NULL,
 created_at TEXT NOT NULL,
 PRIMARY KEY(caller, collection_id, op, request_id)
);`,
	},
	{
		// Sidecar cleanup ownership (TS-15.R8, SIDECAR-DESIGN-2): one row per
		// provider session an attempt created (a native try and its fresh
		// fallback are two), holding the backend that
		// created it, until disposal is confirmed. It is independent of the
		// consumer's formulation state, so edits, resolves, retries and
		// restarts never drop an owed disposal.
		version: 87,
		sql: `CREATE TABLE sidecar_cleanups (
 attempt TEXT NOT NULL CHECK(length(CAST(attempt AS BLOB)) BETWEEN 1 AND 128),
 consumer TEXT NOT NULL,
 owner_id TEXT NOT NULL,
 session TEXT NOT NULL CHECK(length(CAST(session AS BLOB)) BETWEEN 1 AND 256),
 backend_type TEXT NOT NULL CHECK(backend_type IN ('claude-acp','codex-acp')),
 backend_id TEXT NOT NULL,
 model_key TEXT NOT NULL,
 source_cwd TEXT NOT NULL DEFAULT '',
 tries INTEGER NOT NULL DEFAULT 0,
 last_error TEXT NOT NULL DEFAULT '',
 last_tried_at TEXT NOT NULL DEFAULT '',
 created_at TEXT NOT NULL,
 PRIMARY KEY(attempt, session)
);`,
	},
	{
		// Follow-up revisit commands (TS-16.R10/R11, FOLLOWUP-DESIGN-1/2): one
		// collection-scoped receipt owns the frozen bounded payload, the chosen
		// recipient and a New agent identity reserved before its launch.
		version: 88,
		sql: `CREATE TABLE follow_up_revisits (
 collection_id TEXT NOT NULL REFERENCES follow_up_collections(collection_id),
 request_id TEXT NOT NULL CHECK(length(CAST(request_id AS BLOB)) BETWEEN 1 AND 128),
 payload_hash TEXT NOT NULL,
 item_ids TEXT NOT NULL,
 instructions TEXT NOT NULL DEFAULT '' CHECK(length(CAST(instructions AS BLOB)) <= 8192),
 target_kind TEXT NOT NULL CHECK(target_kind IN ('source','agent','new')),
 target_agent_id TEXT NOT NULL DEFAULT '',
 target_name TEXT NOT NULL DEFAULT '',
 launch_json TEXT NOT NULL DEFAULT '' CHECK(length(CAST(launch_json AS BLOB)) <= 8192),
 body TEXT NOT NULL CHECK(length(CAST(body AS BLOB)) <= 8192),
 state TEXT NOT NULL CHECK(state IN ('prepared','launching','launched','sending','uncertain','delivered','discarded')),
 delivery TEXT NOT NULL DEFAULT '',
 effect_id TEXT NOT NULL DEFAULT '',
 error TEXT NOT NULL DEFAULT '' CHECK(length(CAST(error AS BLOB)) <= 2048),
 created_at TEXT NOT NULL,
 updated_at TEXT NOT NULL,
 PRIMARY KEY(collection_id, request_id)
);
CREATE INDEX idx_follow_up_revisits_open ON follow_up_revisits(collection_id, state);`,
	},
	{
		// Follow-up source locators (TS-16.R3, ARCH-POST028-8): the conversation
		// revision a transcript source was saved under and a file source's
		// qualified identity, its path resolved against the source chat's
		// workspace. Earlier rows keep zero and empty and match conservatively.
		version: 89,
		sql: `ALTER TABLE follow_up_sources ADD COLUMN history_revision INTEGER NOT NULL DEFAULT 0;
ALTER TABLE follow_up_sources ADD COLUMN file_identity TEXT NOT NULL DEFAULT '' CHECK(length(CAST(file_identity AS BLOB)) <= 8192);
UPDATE follow_up_sources SET seq_to = seq_from WHERE seq_from > 0 AND seq_to = 0;`,
	},
	{
		// Chat follow-up queue (FS-03.R132–R135, TS-02.R73): the receipt store
		// becomes the queue authority. Delivery gains claimed, writing and
		// withdrawing; pending chat entries carry their generation, entry ID,
		// order and revision beside immutable original-request evidence.
		// Send now admission rows and exact draft-tracked decisions are
		// additive tables. Rebuilt because SQLite cannot widen a CHECK.
		version: 90,
		apply:   migrateChatQueueReceipts,
	},
	{
		version: 91,
		sql:     `ALTER TABLE attachment_receipts ADD COLUMN draft_provisional INTEGER NOT NULL DEFAULT 0;`,
	},
	{
		version: 92,
		apply:   migrateAntigravityQuotaSelection,
	},
	{
		version: 93,
		apply:   migrateAntigravityQuotaCheckReceipt,
	},
	{
		version: 94,
		sql: `CREATE TABLE antigravity_fork_attempts (
 source_agent TEXT PRIMARY KEY,
 source_session TEXT NOT NULL,
 source_generation TEXT NOT NULL,
 source_revision INTEGER NOT NULL,
 source_seq INTEGER NOT NULL,
 binding TEXT NOT NULL,
 attempt TEXT NOT NULL UNIQUE,
 candidate_agent TEXT NOT NULL UNIQUE,
 child_session TEXT NOT NULL DEFAULT '',
 pid INTEGER NOT NULL,
 process_birth_us INTEGER NOT NULL
);`,
	},
	{
		version: 95,
		sql: `ALTER TABLE edit_transitions ADD COLUMN rewind_history_json TEXT NOT NULL DEFAULT ''
CHECK(length(CAST(rewind_history_json AS BLOB)) <= 16384);
ALTER TABLE edit_transitions ADD COLUMN rewind_startup INTEGER NOT NULL DEFAULT 0 CHECK(rewind_startup IN (0,1));`,
	},
	{
		version: 96,
		sql: `ALTER TABLE edit_transitions ADD COLUMN fresh_candidate_json TEXT NOT NULL DEFAULT ''
CHECK(length(CAST(fresh_candidate_json AS BLOB)) <= 4096);`,
	},
	{
		version: 97,
		sql: `ALTER TABLE sidecar_cleanups RENAME TO sidecar_cleanups_v87;
CREATE TABLE sidecar_cleanups (
 attempt TEXT NOT NULL CHECK(length(CAST(attempt AS BLOB)) BETWEEN 1 AND 128),
 consumer TEXT NOT NULL,
 owner_id TEXT NOT NULL,
 session TEXT NOT NULL CHECK(length(CAST(session AS BLOB)) BETWEEN 1 AND 256),
 backend_type TEXT NOT NULL CHECK(backend_type IN ('claude-acp','codex-acp','antigravity-acp')),
 backend_id TEXT NOT NULL,
 model_key TEXT NOT NULL,
 source_cwd TEXT NOT NULL DEFAULT '',
 tries INTEGER NOT NULL DEFAULT 0,
 last_error TEXT NOT NULL DEFAULT '',
 last_tried_at TEXT NOT NULL DEFAULT '',
 created_at TEXT NOT NULL,
 allocation_json TEXT NOT NULL DEFAULT '' CHECK(length(CAST(allocation_json AS BLOB)) <= 8192),
 CHECK((backend_type = 'antigravity-acp') = (allocation_json <> '')),
 PRIMARY KEY(attempt, session)
);
INSERT INTO sidecar_cleanups SELECT *, '' FROM sidecar_cleanups_v87;
DROP TABLE sidecar_cleanups_v87;
CREATE INDEX idx_sidecar_cleanup_owner ON sidecar_cleanups(consumer, owner_id);`,
	},
	{
		version: 98,
		sql: `ALTER TABLE follow_ups ADD COLUMN gen_provenance_json TEXT NOT NULL DEFAULT ''
CHECK(length(CAST(gen_provenance_json AS BLOB)) <= 4096);`,
	},
	{
		version: 99,
		sql:     `ALTER TABLE sessions ADD COLUMN terminal_driver TEXT NOT NULL DEFAULT '';`,
	},
	{
		version: 100,
		sql: `CREATE TABLE terminal_starts (
  agent_id TEXT PRIMARY KEY,
  generation TEXT NOT NULL,
  driver TEXT NOT NULL,
  handle TEXT NOT NULL,
  pid INTEGER NOT NULL DEFAULT 0,
  birth_us INTEGER NOT NULL DEFAULT 0,
  driver_ids TEXT NOT NULL DEFAULT '{}',
  tty TEXT NOT NULL DEFAULT '',
  fresh INTEGER NOT NULL CHECK(fresh IN (0, 1))
);
CREATE TABLE terminal_switches (
  agent_id TEXT PRIMARY KEY REFERENCES agents(agent_id) ON DELETE CASCADE,
  source_checkpoint BLOB NOT NULL
);`,
	},
	{
		version: 101,
		sql: `ALTER TABLE terminal_starts ADD COLUMN prior_session BLOB;
ALTER TABLE terminal_starts ADD COLUMN reason TEXT NOT NULL DEFAULT ''
CHECK(length(CAST(reason AS BLOB)) <= 1024);`,
	},
	{
		version: 102,
		sql: `CREATE INDEX idx_chat_handoff_expiry ON attachment_receipts(handoff_expires_at) WHERE delivery='withdrawing';
CREATE INDEX idx_chat_index_pending ON attachment_receipts(index_pending) WHERE index_pending=1 AND delivery NOT IN ('claimed','writing');`,
	},
	{
		version: 103,
		sql: `DROP INDEX idx_chat_queue;
DROP INDEX idx_attachment_recovery;
CREATE INDEX idx_chat_queue_active ON attachment_receipts(agent_id,queue_order)
WHERE queue_entry_id<>'' AND delivery IN ('held','claimed');
CREATE INDEX idx_attachment_recovery_offered ON attachment_receipts(agent_id)
WHERE delivery IN ('released','failed','unknown') AND dismissed=0 AND recovery_attempt_id='';`,
	},
	{
		version: 104,
		sql: `ALTER TABLE tasks ADD COLUMN ready_order INTEGER NOT NULL DEFAULT 0;
-- Legacy timestamps can tie. Keep their previous deterministic order, including
-- outstanding start claims that can return to their original place.
WITH legacy AS (
  SELECT task_id, ROW_NUMBER() OVER (ORDER BY ready_at, task_id) AS ordinal
  FROM tasks WHERE ready_at IS NOT NULL OR state = 'ready'
)
UPDATE tasks SET ready_order = COALESCE((SELECT ordinal FROM legacy WHERE legacy.task_id = tasks.task_id), 0);
CREATE TABLE task_ready_counter (ordinal INTEGER NOT NULL);
INSERT INTO task_ready_counter SELECT COALESCE(MAX(ready_order), 0) FROM tasks;
DROP INDEX idx_tasks_ready;
CREATE INDEX idx_tasks_ready ON tasks(state, ready_order);

CREATE TRIGGER task_ready_insert AFTER INSERT ON tasks WHEN NEW.state = 'ready'
BEGIN
  UPDATE task_ready_counter SET ordinal = ordinal + 1;
  UPDATE tasks SET ready_order = (SELECT ordinal FROM task_ready_counter) WHERE task_id = NEW.task_id;
END;
-- Fresh readiness stamps ready_at. A deferred start retains ready_at and its
-- original ordinal by omitting that column from its update.
CREATE TRIGGER task_ready_transition AFTER UPDATE OF ready_at ON tasks WHEN NEW.state = 'ready'
BEGIN
  UPDATE task_ready_counter SET ordinal = ordinal + 1;
  UPDATE tasks SET ready_order = (SELECT ordinal FROM task_ready_counter) WHERE task_id = NEW.task_id;
END;`,
	},
	{
		version: 105,
		sql: `ALTER TABLE running ADD COLUMN boot_id TEXT NOT NULL DEFAULT '';
ALTER TABLE running ADD COLUMN start_ticks INTEGER NOT NULL DEFAULT 0;
ALTER TABLE terminal_starts ADD COLUMN boot_id TEXT NOT NULL DEFAULT '';
ALTER TABLE terminal_starts ADD COLUMN start_ticks INTEGER NOT NULL DEFAULT 0;
ALTER TABLE antigravity_fork_attempts ADD COLUMN boot_id TEXT NOT NULL DEFAULT '';
ALTER TABLE antigravity_fork_attempts ADD COLUMN start_ticks INTEGER NOT NULL DEFAULT 0;`,
	},
	{
		version: 106,
		sql: `CREATE INDEX idx_tasks_runtime_claim ON tasks(runtime_claim);
CREATE INDEX idx_tasks_ready_target ON tasks(COALESCE(NULLIF(assigned_agent_id,''),target_agent_id),ready_order)
WHERE state='ready';`,
	},
	{
		version: 107,
		sql: `ALTER TABLE attachment_receipts ADD COLUMN question_id TEXT;
ALTER TABLE attachment_receipts ADD COLUMN question_native_session TEXT;
ALTER TABLE attachment_receipts ADD COLUMN question_dispatch_owner TEXT;
CREATE INDEX idx_question_receipts ON attachment_receipts(agent_id,question_id) WHERE question_id IS NOT NULL;
CREATE UNIQUE INDEX idx_question_current_attempt ON attachment_receipts(agent_id,question_id)
WHERE question_id IS NOT NULL AND delivery<>'failed';
CREATE INDEX idx_question_reuse_fence ON attachment_receipts(question_native_session)
WHERE question_dispatch_owner IS NOT NULL;
CREATE TRIGGER preserve_question_reuse_fence BEFORE DELETE ON attachment_receipts
WHEN OLD.question_dispatch_owner IS NOT NULL
BEGIN
  SELECT RAISE(ABORT, 'question dispatch requires verified retirement');
END;
DROP INDEX IF EXISTS idx_attachment_recovery_offered;
CREATE INDEX idx_attachment_recovery_offered ON attachment_receipts(agent_id)
WHERE question_id IS NULL AND delivery IN ('released','failed','unknown') AND dismissed=0 AND recovery_attempt_id='';`,
	},
	{
		version: 108,
		sql: `CREATE TABLE quota_retired_notices (
  agent_id TEXT NOT NULL REFERENCES agents(agent_id) ON DELETE CASCADE,
  episode_id TEXT NOT NULL,
  attempt_token TEXT NOT NULL,
  continued_generation TEXT NOT NULL,
  continued_turn TEXT NOT NULL,
  notice_key TEXT NOT NULL,
  PRIMARY KEY(agent_id, episode_id, attempt_token)
);
CREATE INDEX idx_quota_intents_notice_repair ON quota_intents(agent_id, episode_id, attempt_token)
WHERE provider_started=1 AND (
  ((notice_key<>'' OR success_confirmed=1) AND (notice_confirmed=0 OR state='claimed')) OR
  (success_confirmed=1 AND state='needs_attention' AND reason_code='uncertain_delivery')
);`,
	},
	{
		version: 109,
		sql: `ALTER TABLE running ADD COLUMN checkout_path TEXT NOT NULL DEFAULT '';
ALTER TABLE running ADD COLUMN checkout_identity TEXT NOT NULL DEFAULT '';`,
	},
	{
		version: 110,
		// Legacy receipts may already share a target. New reservations are
		// checked in the admission transaction without rewriting those rows.
		sql: `CREATE INDEX idx_follow_up_revisits_reserved_target ON follow_up_revisits(target_agent_id)
WHERE target_kind = 'new' AND state NOT IN ('delivered','discarded');`,
	},
	{
		// Creator and saver snapshots, agent command replay, and spent
		// creation keys (TS-14.R36–R37). Legacy command IDs keep their meaning.
		version: 111,
		sql: `
ALTER TABLE think_tanks ADD COLUMN actor_kind TEXT NOT NULL DEFAULT 'human';
ALTER TABLE think_tanks ADD COLUMN actor_id TEXT NOT NULL DEFAULT '';
ALTER TABLE think_tanks ADD COLUMN actor_name TEXT NOT NULL DEFAULT 'You';
UPDATE think_tanks SET actor_kind = 'pipeline', actor_id = pipeline_run_id, actor_name = 'Pipeline'
 WHERE pipeline_run_id <> '';
ALTER TABLE think_tanks ADD COLUMN agent_create_key TEXT;
ALTER TABLE think_tanks ADD COLUMN agent_create_intent TEXT NOT NULL DEFAULT '';
CREATE UNIQUE INDEX idx_think_tank_agent_create ON think_tanks(agent_create_key)
 WHERE agent_create_key IS NOT NULL;
CREATE TABLE think_tank_spent_creates (command_key TEXT PRIMARY KEY NOT NULL);
ALTER TABLE think_tank_templates ADD COLUMN actor_kind TEXT NOT NULL DEFAULT 'human';
ALTER TABLE think_tank_templates ADD COLUMN actor_id TEXT NOT NULL DEFAULT '';
ALTER TABLE think_tank_templates ADD COLUMN actor_name TEXT NOT NULL DEFAULT 'You';
ALTER TABLE think_tank_templates ADD COLUMN agent_save_key TEXT;
CREATE UNIQUE INDEX idx_think_tank_agent_template_save ON think_tank_templates(agent_save_key)
 WHERE agent_save_key IS NOT NULL;`,
	},
	{
		version: 112,
		// Brief authorship survives reuse; exact goal-file cleanup survives
		// a crash after the room deletion commits (TS-14.R36–R37).
		sql: `
ALTER TABLE think_tanks ADD COLUMN judge_brief_actor TEXT NOT NULL DEFAULT 'null';
ALTER TABLE think_tank_members ADD COLUMN brief_actor TEXT NOT NULL DEFAULT 'null';
CREATE TABLE think_tank_blob_cleanup (
  command_id TEXT NOT NULL,
  blob_id TEXT NOT NULL,
  PRIMARY KEY(command_id, blob_id)
);
CREATE TABLE think_tank_discovery (
  seq INTEGER PRIMARY KEY AUTOINCREMENT,
  room_id TEXT NOT NULL UNIQUE REFERENCES think_tanks(room_id) ON DELETE CASCADE
);
INSERT INTO think_tank_discovery(room_id) SELECT room_id FROM think_tanks ORDER BY rowid;
CREATE TRIGGER think_tank_discovery_insert AFTER INSERT ON think_tanks BEGIN
  INSERT INTO think_tank_discovery(room_id) VALUES (NEW.room_id);
END;`,
	},
	{
		version: 113,
		sql: `
ALTER TABLE think_tank_inputs ADD COLUMN actor TEXT NOT NULL DEFAULT 'null';
ALTER TABLE think_tank_entries ADD COLUMN actor TEXT NOT NULL DEFAULT 'null';
ALTER TABLE think_tanks ADD COLUMN end_actor TEXT NOT NULL DEFAULT 'null';
CREATE TABLE think_tank_room_commands (
  room_id TEXT NOT NULL REFERENCES think_tanks(room_id) ON DELETE CASCADE,
  command_key TEXT NOT NULL,
  intent TEXT NOT NULL,
  operation TEXT NOT NULL,
  actor TEXT NOT NULL,
  result TEXT NOT NULL,
  created_at TEXT NOT NULL,
  PRIMARY KEY(room_id, command_key)
);
CREATE TABLE think_tank_annotation_launches (
  room_id TEXT NOT NULL REFERENCES think_tanks(room_id) ON DELETE CASCADE,
  command_key TEXT NOT NULL,
  intent TEXT NOT NULL,
  agent_id TEXT NOT NULL UNIQUE,
  generation TEXT NOT NULL,
  state TEXT NOT NULL CHECK(state IN ('launching','confirmed','failed','uncertain','delivered')),
  active INTEGER NOT NULL CHECK(active IN (0,1)),
  PRIMARY KEY(room_id, command_key)
);
CREATE TRIGGER think_tank_annotation_confirm_start AFTER INSERT ON running
WHEN NEW.interface = 'chat' BEGIN
  UPDATE think_tanks SET revision = revision + 1, updated_at = NEW.started_at
    WHERE room_id IN (SELECT room_id FROM think_tank_annotation_launches
      WHERE agent_id = NEW.agent_id AND generation = NEW.generation AND active = 1 AND state = 'launching');
  UPDATE think_tank_annotation_launches SET state = 'confirmed'
    WHERE agent_id = NEW.agent_id AND generation = NEW.generation AND active = 1 AND state = 'launching';
END;`,
	},
	{
		version: 114,
		sql: `
CREATE TABLE side_chat_creations (
  parent_agent_id TEXT NOT NULL REFERENCES agents(agent_id),
  command_id TEXT NOT NULL CHECK(length(CAST(command_id AS BLOB)) BETWEEN 1 AND 128),
  child_agent_id TEXT NOT NULL UNIQUE CHECK(child_agent_id <> parent_agent_id),
  payload_hash TEXT NOT NULL CHECK(length(payload_hash) = 64),
  created_at TEXT NOT NULL,
  published INTEGER NOT NULL DEFAULT 0 CHECK(published IN (0,1)),
  PRIMARY KEY(parent_agent_id, command_id)
);`,
	},
	{
		version: 115,
		sql: `
ALTER TABLE side_chat_creations ADD COLUMN phase TEXT NOT NULL DEFAULT 'allocating'
  CHECK(phase IN ('allocating','published','refused','uncertain','dismissed'));
ALTER TABLE side_chat_creations ADD COLUMN reason TEXT NOT NULL DEFAULT '';
ALTER TABLE side_chat_creations ADD COLUMN input_json TEXT NOT NULL DEFAULT ''
  CHECK(length(CAST(input_json AS BLOB)) <= 98304);
ALTER TABLE side_chat_creations ADD COLUMN input_kind TEXT NOT NULL DEFAULT 'prompt'
  CHECK(input_kind IN ('prompt','annotation','side_chat_status'));
ALTER TABLE side_chat_creations ADD COLUMN native_session_id TEXT NOT NULL DEFAULT '';
ALTER TABLE side_chat_creations ADD COLUMN allocation_started INTEGER NOT NULL DEFAULT 0
  CHECK(allocation_started IN (0,1));
ALTER TABLE side_chat_creations ADD COLUMN pid INTEGER NOT NULL DEFAULT 0;
ALTER TABLE side_chat_creations ADD COLUMN process_birth_us INTEGER NOT NULL DEFAULT 0;
ALTER TABLE side_chat_creations ADD COLUMN boot_id TEXT NOT NULL DEFAULT '';
ALTER TABLE side_chat_creations ADD COLUMN start_ticks INTEGER NOT NULL DEFAULT 0;
CREATE TABLE side_chat_links (
  child_agent_id TEXT PRIMARY KEY REFERENCES agents(agent_id),
  parent_agent_id TEXT NOT NULL REFERENCES agents(agent_id),
  project TEXT NOT NULL,
  route TEXT NOT NULL CHECK(route IN ('native_fork','transcript')),
  active INTEGER NOT NULL DEFAULT 1 CHECK(active IN (0,1)),
  follow_enabled INTEGER NOT NULL DEFAULT 1 CHECK(follow_enabled IN (0,1)),
  link_version INTEGER NOT NULL DEFAULT 1,
  parent_revision INTEGER NOT NULL,
  covered_seq INTEGER NOT NULL,
  source_seq INTEGER NOT NULL,
  CHECK(child_agent_id <> parent_agent_id)
);
CREATE INDEX idx_side_chat_parent ON side_chat_links(parent_agent_id, active, child_agent_id);`,
	},
	{
		version: 116,
		sql:     sideChatContextSchema,
	},
	{
		// Card facts recorded where their transitions commit (TS-02.R74).
		version: 117,
		sql: `
ALTER TABLE status ADD COLUMN state_since INTEGER NOT NULL DEFAULT 0;
CREATE TABLE agent_replies (
  agent_id TEXT PRIMARY KEY REFERENCES agents(agent_id) ON DELETE CASCADE,
  replied_at INTEGER NOT NULL DEFAULT 0,
  opened_at INTEGER NOT NULL DEFAULT 0
);`,
	},
	{
		version: 118,
		sql:     sideChatStatusRemovalSchema,
	},
	{
		version: 119,
		sql: `CREATE TABLE project_group_rename_receipts (
  project TEXT PRIMARY KEY NOT NULL,
  token TEXT NOT NULL
);`,
	},
}

func migrateTaskCommitment(tx *sql.Tx) error {
	var found int
	if err := tx.QueryRow(`SELECT COUNT(*) FROM pragma_table_info('tasks') WHERE name = 'continuation_pending'`).Scan(&found); err != nil || found == 0 {
		return err
	}
	_, err := tx.Exec(`
DROP INDEX IF EXISTS idx_tasks_active_assignee;
UPDATE tasks SET ` + clearTaskContinuation + `
WHERE state IN ('finished','dependency_failed') AND
  (continuation_pending <> 0 OR resume_needed <> 0 OR pending_yield <> 0);
CREATE UNIQUE INDEX idx_tasks_active_assignee ON tasks(assigned_agent_id)
WHERE assigned_agent_id IS NOT NULL AND ` + taskCommitmentClause + `;`)
	return err
}

func addConversationTurn(tx *sql.Tx) error {
	var found int
	if err := tx.QueryRow(`SELECT COUNT(*) FROM sqlite_master WHERE type = 'table' AND name = 'turn_budget'`).Scan(&found); err != nil || found == 0 {
		return err
	}
	_, err := tx.Exec(`
ALTER TABLE turn_budget ADD COLUMN generation TEXT NOT NULL DEFAULT '';
ALTER TABLE turn_budget ADD COLUMN origin_kind TEXT NOT NULL DEFAULT '' CHECK(origin_kind IN ('', 'person', 'mail', 'task', 'quota', 'room', 'owner_continuation'));
ALTER TABLE turn_budget ADD COLUMN origin_id TEXT;
ALTER TABLE turn_budget ADD COLUMN state TEXT NOT NULL DEFAULT 'ended' CHECK(state IN ('running', 'ended'));
ALTER TABLE turn_budget ADD COLUMN outcome TEXT NOT NULL DEFAULT '';
ALTER TABLE turn_budget ADD COLUMN started_at TEXT;
ALTER TABLE turn_budget ADD COLUMN ended_at TEXT;`)
	return err
}

func addPipelineInputOrigin(tx *sql.Tx) error {
	var found int
	if err := tx.QueryRow(`SELECT COUNT(*) FROM sqlite_master WHERE type = 'table' AND name = 'attachment_receipts'`).Scan(&found); err != nil || found == 0 {
		return err
	}
	_, err := tx.Exec(`ALTER TABLE attachment_receipts ADD COLUMN origin_task_id TEXT NOT NULL DEFAULT '';
ALTER TABLE attachment_receipts ADD COLUMN origin_question TEXT NOT NULL DEFAULT '';`)
	return err
}

func addPipelineRecoverySweep(tx *sql.Tx) error {
	var found int
	if err := tx.QueryRow(`SELECT COUNT(*) FROM sqlite_master WHERE type = 'table' AND name = 'pipeline_runs'`).Scan(&found); err != nil || found == 0 {
		return err
	}
	_, err := tx.Exec(`ALTER TABLE pipeline_runs ADD COLUMN owner_stall_turn_key TEXT NOT NULL DEFAULT '';
ALTER TABLE tasks ADD COLUMN pipeline_recovery_kind TEXT NOT NULL DEFAULT '';`)
	return err
}

// addPipelineVisitProvenance follows addPipelineDecisions for a legacy
// database without pipeline tables.
func addPipelineVisitProvenance(tx *sql.Tx) error {
	var found int
	if err := tx.QueryRow(`SELECT COUNT(*) FROM sqlite_master WHERE type = 'table' AND name = 'pipeline_stage_tasks'`).Scan(&found); err != nil || found == 0 {
		return err
	}
	_, err := tx.Exec(`ALTER TABLE pipeline_stage_tasks ADD COLUMN decision_source_task_id TEXT NOT NULL DEFAULT '';
ALTER TABLE pipeline_stage_tasks ADD COLUMN input_refs_json TEXT NOT NULL DEFAULT '';`)
	return err
}

// addPipelineDecisions follows addPipelineVisits for a legacy database
// without pipeline tables.
func addPipelineDecisions(tx *sql.Tx) error {
	var found int
	if err := tx.QueryRow(`SELECT COUNT(*) FROM sqlite_master WHERE type = 'table' AND name = 'pipeline_stage_tasks'`).Scan(&found); err != nil || found == 0 {
		return err
	}
	_, err := tx.Exec(`ALTER TABLE pipeline_stage_tasks ADD COLUMN decision_json TEXT NOT NULL DEFAULT '';
ALTER TABLE pipeline_stage_tasks ADD COLUMN approved_at TEXT NOT NULL DEFAULT '';
ALTER TABLE pipeline_runs ADD COLUMN recovery_rounds_used INTEGER NOT NULL DEFAULT 0;
ALTER TABLE pipeline_runs ADD COLUMN recovery_effect_key TEXT NOT NULL DEFAULT '';
ALTER TABLE pipeline_runs ADD COLUMN owner_stall_turns INTEGER NOT NULL DEFAULT 0;
ALTER TABLE pipeline_runs ADD COLUMN pause_question TEXT NOT NULL DEFAULT '';`)
	return err
}

// addPipelineVisits follows addStatusBackgroundRunning: a synthetic legacy
// database without the stage-task table has nothing to extend.
func addPipelineVisits(tx *sql.Tx) error {
	var found int
	if err := tx.QueryRow(`SELECT COUNT(*) FROM sqlite_master WHERE type = 'table' AND name = 'pipeline_stage_tasks'`).Scan(&found); err != nil || found == 0 {
		return err
	}
	_, err := tx.Exec(`ALTER TABLE pipeline_stage_tasks ADD COLUMN visit_sequence INTEGER NOT NULL DEFAULT 0;
UPDATE pipeline_stage_tasks SET visit_sequence = (SELECT COUNT(*) FROM pipeline_stage_tasks q
  WHERE q.run_id = pipeline_stage_tasks.run_id AND (q.stage_index < pipeline_stage_tasks.stage_index
    OR (q.stage_index = pipeline_stage_tasks.stage_index AND q.attempt_number <= pipeline_stage_tasks.attempt_number)));
CREATE UNIQUE INDEX idx_pipeline_stage_visits ON pipeline_stage_tasks(run_id, visit_sequence);
ALTER TABLE pipeline_runs ADD COLUMN current_task_id TEXT NOT NULL DEFAULT '';
UPDATE pipeline_runs SET current_task_id = COALESCE((SELECT p.task_id FROM pipeline_stage_tasks p
  WHERE p.run_id = pipeline_runs.run_id ORDER BY p.visit_sequence DESC LIMIT 1), '');`)
	return err
}

// addPipelineWorkspaces follows addStatusBackgroundRunning for the sessions
// column: a synthetic legacy database without that table has nothing to extend.
func addPipelineWorkspaces(tx *sql.Tx) error {
	if _, err := tx.Exec(`
CREATE TABLE pipeline_workspaces (
  workspace_id     TEXT PRIMARY KEY,
  run_id           TEXT NOT NULL UNIQUE,
  request_id       TEXT NOT NULL UNIQUE,
  project          TEXT NOT NULL,
  project_name     TEXT NOT NULL DEFAULT '',
  run_name         TEXT NOT NULL DEFAULT '',
  mode             TEXT NOT NULL,
  selection_digest TEXT NOT NULL DEFAULT '',
  repo_path        TEXT NOT NULL DEFAULT '',
  base             TEXT NOT NULL DEFAULT '',
  base_commit      TEXT NOT NULL DEFAULT '',
  branch           TEXT NOT NULL DEFAULT '',
  checkout_path    TEXT NOT NULL,
  setup_command    TEXT NOT NULL DEFAULT '',
  state            TEXT NOT NULL,
  owned            INTEGER NOT NULL DEFAULT 0,
  revision         INTEGER NOT NULL DEFAULT 1,
  error            TEXT NOT NULL DEFAULT '',
  setup_ok         INTEGER,
  setup_at         TEXT,
  setup_output     TEXT NOT NULL DEFAULT '',
  removal_eligible INTEGER NOT NULL DEFAULT 0,
  created_at       TEXT NOT NULL,
  updated_at       TEXT NOT NULL
);
CREATE INDEX idx_pipeline_workspaces_project ON pipeline_workspaces(project, created_at, workspace_id);`); err != nil {
		return err
	}
	var found int
	if err := tx.QueryRow(`SELECT COUNT(*) FROM sqlite_master WHERE type = 'table' AND name = 'sessions'`).Scan(&found); err != nil || found == 0 {
		return err
	}
	_, err := tx.Exec(`ALTER TABLE sessions ADD COLUMN workspace_id TEXT NOT NULL DEFAULT '';
CREATE INDEX idx_sessions_workspace ON sessions(workspace_id) WHERE workspace_id != '';`)
	return err
}

// addStatusBackgroundRunning follows addScheduleNextDueWall: a synthetic
// legacy database without the status table has nothing to extend.
func addStatusBackgroundRunning(tx *sql.Tx) error {
	var found int
	if err := tx.QueryRow(`SELECT COUNT(*) FROM sqlite_master WHERE type = 'table' AND name = 'status'`).Scan(&found); err != nil || found == 0 {
		return err
	}
	_, err := tx.Exec(`ALTER TABLE status ADD COLUMN background_running INTEGER NOT NULL DEFAULT 0`)
	return err
}

// addScheduleNextDueWall follows addTimedStarts: a synthetic legacy database
// without the schedule table has nothing to extend.
func addScheduleNextDueWall(tx *sql.Tx) error {
	var found int
	if err := tx.QueryRow(`SELECT COUNT(*) FROM sqlite_master WHERE type = 'table' AND name = 'task_schedules'`).Scan(&found); err != nil || found == 0 {
		return err
	}
	_, err := tx.Exec(`ALTER TABLE task_schedules ADD COLUMN next_due_wall TEXT NOT NULL DEFAULT ''`)
	return err
}

// addTimedStarts follows addPipelineControllerFields: a synthetic legacy
// database without the task tables has nothing to extend.
func addTimedStarts(tx *sql.Tx) error {
	var found int
	if err := tx.QueryRow(`SELECT COUNT(*) FROM sqlite_master WHERE type = 'table' AND name = 'task_arms'`).Scan(&found); err != nil || found == 0 {
		return err
	}
	_, err := tx.Exec(`ALTER TABLE task_arms ADD COLUMN due_at TEXT;
ALTER TABLE task_arms ADD COLUMN on_time_only INTEGER NOT NULL DEFAULT 0;
CREATE INDEX idx_task_arms_due ON task_arms(due_at, arm_id)
 WHERE kind = 'time' AND state = 'unsatisfied';
ALTER TABLE tasks ADD COLUMN schedule_id TEXT NOT NULL DEFAULT '';
ALTER TABLE tasks ADD COLUMN scheduled_for TEXT;
ALTER TABLE tasks ADD COLUMN late_start INTEGER NOT NULL DEFAULT 0;
CREATE TABLE task_schedules (
 schedule_id TEXT PRIMARY KEY,
 project TEXT NOT NULL,
 display_name TEXT NOT NULL,
 instruction TEXT NOT NULL,
 target_kind TEXT NOT NULL,
 target_agent_id TEXT NOT NULL DEFAULT '',
 role TEXT NOT NULL DEFAULT '',
 backend TEXT NOT NULL DEFAULT '',
 model TEXT NOT NULL DEFAULT '',
 effort TEXT NOT NULL DEFAULT '',
 fast INTEGER NOT NULL DEFAULT 0,
 group_name TEXT NOT NULL DEFAULT '',
 rule_json TEXT NOT NULL,
 on_time_only INTEGER NOT NULL DEFAULT 1,
 state TEXT NOT NULL CHECK(state IN ('active','paused','finished')),
 pause_reason TEXT NOT NULL DEFAULT '',
 created_by_kind TEXT NOT NULL,
 created_by_agent_id TEXT NOT NULL DEFAULT '',
 created_by_generation TEXT NOT NULL DEFAULT '',
 next_due_at TEXT,
 occurrences_elapsed INTEGER NOT NULL DEFAULT 0,
 last_occurrence_at TEXT,
 last_disposition TEXT NOT NULL DEFAULT '',
 last_task_id TEXT NOT NULL DEFAULT '',
 revision INTEGER NOT NULL DEFAULT 1,
 created_at TEXT NOT NULL,
 updated_at TEXT NOT NULL
);
CREATE INDEX idx_task_schedules_due ON task_schedules(state, next_due_at, schedule_id);
CREATE INDEX idx_task_schedules_project ON task_schedules(project, created_at, schedule_id);
CREATE TABLE task_schedule_attachments (
 schedule_id TEXT NOT NULL REFERENCES task_schedules(schedule_id) ON DELETE CASCADE,
 context_ref_id TEXT NOT NULL,
 label TEXT NOT NULL DEFAULT '',
 description TEXT NOT NULL DEFAULT '',
 PRIMARY KEY (schedule_id, context_ref_id)
);`)
	return err
}

func addPipelineControllerFields(tx *sql.Tx) error {
	var found int
	if err := tx.QueryRow(`SELECT COUNT(*) FROM sqlite_master WHERE type = 'table' AND name = 'pipeline_runs'`).Scan(&found); err != nil || found == 0 {
		return err
	}
	_, err := tx.Exec(`ALTER TABLE pipeline_runs ADD COLUMN controller_failures INTEGER NOT NULL DEFAULT 0;
ALTER TABLE pipeline_runs ADD COLUMN controller_retry_at TEXT;
ALTER TABLE pipeline_runs ADD COLUMN controller_last_error TEXT NOT NULL DEFAULT '';`)
	return err
}

// migrateQuotaChecks rebuilds quota_intents for the check chain and its
// closed reasons. Old rows keep their state, start with no allowance and are
// never armed; a known-reset due is raised only to meet reset + 60 seconds.
func migrateQuotaChecks(tx *sql.Tx) error {
	var existing int
	if err := tx.QueryRow(`SELECT COUNT(*) FROM quota_intents`).Scan(&existing); err != nil {
		return err
	}
	if _, err := tx.Exec(`ALTER TABLE quota_intents RENAME TO quota_intents_v53;
DROP INDEX idx_quota_intents_due;
CREATE TABLE quota_intents (
  agent_id TEXT PRIMARY KEY REFERENCES agents(agent_id) ON DELETE CASCADE,
  episode_id TEXT NOT NULL,
  revision INTEGER NOT NULL CHECK (revision > 0),
  source_generation TEXT NOT NULL,
  executing_turn TEXT NOT NULL,
  owner_json TEXT NOT NULL CHECK (length(CAST(owner_json AS BLOB)) <= 1024),
  observed_at TEXT NOT NULL,
  reset_at TEXT,
  due_at TEXT,
  state TEXT NOT NULL CHECK (state IN ('disabled','unknown_reset','scheduled','deferred','claimed','continued','cancelled','needs_attention')),
  reason_code TEXT NOT NULL DEFAULT '' CHECK (reason_code IN ('','busy','capacity','store_failure','owner_unavailable','project_ineligible','archived','provider_start_failed','uncertain_delivery','non_quota_failure','invalid_owner',
    'check_unsupported','check_failed','check_timeout','check_exhausted','check_interrupted','check_cleanup_failed','check_ready_but_quota')),
  attempt_token TEXT NOT NULL DEFAULT '',
  provider_started INTEGER NOT NULL DEFAULT 0 CHECK (provider_started IN (0, 1)),
  continued_generation TEXT NOT NULL DEFAULT '',
  continued_turn TEXT NOT NULL DEFAULT '',
  notice_key TEXT NOT NULL DEFAULT '',
  notice_confirmed INTEGER NOT NULL DEFAULT 0 CHECK (notice_confirmed IN (0, 1)),
  success_confirmed INTEGER NOT NULL DEFAULT 0 CHECK (success_confirmed IN (0, 1)),
  manual_generation TEXT NOT NULL DEFAULT '',
  manual_turn TEXT NOT NULL DEFAULT '',
  updated_at TEXT NOT NULL,
  chain_id TEXT NOT NULL CHECK (length(CAST(chain_id AS BLOB)) BETWEEN 1 AND 256),
  next_action TEXT NOT NULL DEFAULT 'continue' CHECK (next_action IN ('continue','check')),
  checks_started INTEGER NOT NULL DEFAULT 0 CHECK (checks_started BETWEEN 0 AND 6),
  reset_source TEXT NOT NULL DEFAULT '' CHECK (reset_source IN ('','structured','text')),
  check_started INTEGER NOT NULL DEFAULT 0 CHECK (check_started IN (0, 1)),
  check_ready INTEGER NOT NULL DEFAULT 0 CHECK (check_ready IN (0, 1)),
  check_backend TEXT NOT NULL DEFAULT '' CHECK (check_backend IN ('','claude-acp','codex-acp')),
  check_session TEXT NOT NULL DEFAULT '' CHECK (length(CAST(check_session AS BLOB)) <= 256),
  CHECK (check_session = '' OR check_backend <> '')
);`); err != nil {
		return err
	}
	if existing > 0 {
		if _, err := tx.Exec(`INSERT INTO quota_intents(agent_id, episode_id, revision, source_generation, executing_turn, owner_json, observed_at, reset_at, due_at, state, reason_code, attempt_token, provider_started, continued_generation, continued_turn, notice_key, notice_confirmed, success_confirmed, manual_generation, manual_turn, updated_at, chain_id)
SELECT agent_id, episode_id, revision, source_generation, executing_turn, owner_json, observed_at, reset_at,
  CASE WHEN reset_at IS NOT NULL AND due_at IS NOT NULL AND due_at < strftime('%Y-%m-%dT%H:%M:%SZ', reset_at, '+60 seconds')
    THEN strftime('%Y-%m-%dT%H:%M:%SZ', reset_at, '+60 seconds') ELSE due_at END,
  state, reason_code, attempt_token, provider_started, continued_generation, continued_turn, notice_key, notice_confirmed, success_confirmed, manual_generation, manual_turn, updated_at, episode_id
FROM quota_intents_v53`); err != nil {
			return err
		}
	}
	_, err := tx.Exec(`DROP TABLE quota_intents_v53;
CREATE INDEX idx_quota_intents_due ON quota_intents(due_at, agent_id)
  WHERE state IN ('scheduled','deferred') AND due_at IS NOT NULL;`)
	return err
}

func migrateAttachmentReceipts(tx *sql.Tx) error {
	var existing int
	if err := tx.QueryRow(`SELECT COUNT(*) FROM attachment_receipts`).Scan(&existing); err != nil {
		return err
	}
	if _, err := tx.Exec(`ALTER TABLE attachment_receipts RENAME TO attachment_receipts_v50;
DROP INDEX idx_attachment_recovery;
CREATE TABLE attachment_receipts (
 agent_id TEXT NOT NULL REFERENCES agents(agent_id) ON DELETE CASCADE,
 request_id TEXT NOT NULL,
 payload_hash TEXT NOT NULL,
 message_json TEXT NOT NULL CHECK(length(CAST(message_json AS BLOB)) <= 98304),
 action TEXT NOT NULL CHECK(action IN ('prompt','steer')),
 delivery TEXT NOT NULL CHECK(delivery IN ('prepared','held','submitted','released','failed','unknown')),
 outcome TEXT NOT NULL DEFAULT '',
 dismissed INTEGER NOT NULL DEFAULT 0 CHECK(dismissed IN (0,1)),
 updated_at TEXT NOT NULL,
 PRIMARY KEY(agent_id,request_id)
);`); err != nil {
		return err
	}
	// Some migration fixtures intentionally omit the agents table and contain
	// no receipts. Only populated databases need the foreign-key checked copy.
	if existing > 0 {
		if _, err := tx.Exec(`INSERT INTO attachment_receipts SELECT * FROM attachment_receipts_v50`); err != nil {
			return err
		}
	}
	_, err := tx.Exec(`DROP TABLE attachment_receipts_v50;
CREATE INDEX idx_attachment_recovery ON attachment_receipts(agent_id,updated_at)
WHERE delivery IN ('released','failed') AND dismissed = 0;`)
	return err
}

// migrateQuotaSnapshotResetSource rebuilds quota_intents from its own stored
// definition with reset_source also accepting 'snapshot'; no column, row or
// index changes (TS-02.R65).
func migrateQuotaSnapshotResetSource(tx *sql.Tx) error {
	const oldCheck = `CHECK (reset_source IN ('','structured','text'))`
	var ddl string
	if err := tx.QueryRow(`SELECT sql FROM sqlite_master WHERE type='table' AND name='quota_intents'`).Scan(&ddl); err != nil {
		return err
	}
	if !strings.Contains(ddl, oldCheck) {
		return fmt.Errorf("state: quota_intents reset_source check not found")
	}
	ddl = strings.Replace(ddl, oldCheck, `CHECK (reset_source IN ('','structured','text','snapshot'))`, 1)
	// Copy through a temporary table rather than renaming: a rename revalidates
	// every schema reference, which a partial legacy schema can fail.
	_, err := tx.Exec(`CREATE TEMP TABLE quota_intents_v73 AS SELECT * FROM quota_intents;
DROP TABLE quota_intents;
` + ddl + `;
INSERT INTO quota_intents SELECT * FROM temp.quota_intents_v73;
DROP TABLE temp.quota_intents_v73;
CREATE INDEX idx_quota_intents_due ON quota_intents(due_at, agent_id)
  WHERE state IN ('scheduled','deferred') AND due_at IS NOT NULL;`)
	return err
}

// migrateAntigravityQuotaSelection keeps existing episode and cleanup receipts
// while widening the closed hold reason and adding the selection binding.
func migrateAntigravityQuotaSelection(tx *sql.Tx) error {
	var ddl string
	if err := tx.QueryRow(`SELECT sql FROM sqlite_master WHERE type='table' AND name='quota_intents'`).Scan(&ddl); err != nil {
		return err
	}
	const oldCheck = "'check_ready_but_quota'))"
	if !strings.Contains(ddl, oldCheck) {
		return fmt.Errorf("state: quota_intents reason_code check not found")
	}
	ddl = strings.Replace(ddl, oldCheck, "'check_ready_but_quota','selection_unavailable'))", 1)
	_, err := tx.Exec(`CREATE TEMP TABLE quota_intents_v91 AS SELECT * FROM quota_intents;
DROP TABLE quota_intents;
` + ddl + `;
INSERT INTO quota_intents SELECT * FROM temp.quota_intents_v91;
DROP TABLE temp.quota_intents_v91;
ALTER TABLE quota_intents ADD COLUMN antigravity_selection TEXT NOT NULL DEFAULT '' CHECK(length(antigravity_selection) <= 80);
CREATE INDEX idx_quota_intents_due ON quota_intents(due_at, agent_id)
  WHERE state IN ('scheduled','deferred') AND due_at IS NOT NULL;`)
	return err
}

// Existing ready rows have no attributed Antigravity check result.
func migrateAntigravityQuotaCheckReceipt(tx *sql.Tx) error {
	var ddl string
	if err := tx.QueryRow(`SELECT sql FROM sqlite_master WHERE type='table' AND name='quota_intents'`).Scan(&ddl); err != nil {
		return err
	}
	const oldCheck = "check_backend IN ('','claude-acp','codex-acp')"
	if !strings.Contains(ddl, oldCheck) {
		return fmt.Errorf("state: quota_intents check_backend check not found")
	}
	ddl = strings.Replace(ddl, oldCheck, "check_backend IN ('','claude-acp','codex-acp','antigravity-acp')", 1)
	_, err := tx.Exec(`CREATE TEMP TABLE quota_intents_v92 AS SELECT * FROM quota_intents;
DROP TABLE quota_intents;
` + ddl + `;
INSERT INTO quota_intents SELECT * FROM temp.quota_intents_v92;
DROP TABLE temp.quota_intents_v92;
ALTER TABLE quota_intents ADD COLUMN antigravity_checked_selection TEXT NOT NULL DEFAULT '' CHECK(length(antigravity_checked_selection) <= 80);
CREATE INDEX idx_quota_intents_due ON quota_intents(due_at, agent_id)
  WHERE state IN ('scheduled','deferred') AND due_at IS NOT NULL;`)
	return err
}

// attachmentReceiptsV89Columns are the receipt columns before the chat queue
// rebuild; earlier databases may have added them in a different order.
const attachmentReceiptsV89Columns = `agent_id,request_id,payload_hash,message_json,action,delivery,outcome,dismissed,updated_at,
assignment_task_id,source_agent_id,recovery_attempt_id,recovery_attempt_hash,claimed_task_id,quota_chain_id,origin_task_id,origin_question`

func migrateChatQueueReceipts(tx *sql.Tx) error {
	var found int
	if err := tx.QueryRow(`SELECT COUNT(*) FROM sqlite_master WHERE type = 'table' AND name = 'attachment_receipts'`).Scan(&found); err != nil || found == 0 {
		return err
	}
	var existing int
	if err := tx.QueryRow(`SELECT COUNT(*) FROM attachment_receipts`).Scan(&existing); err != nil {
		return err
	}
	if _, err := tx.Exec(`ALTER TABLE attachment_receipts RENAME TO attachment_receipts_v89;
DROP INDEX IF EXISTS idx_attachment_recovery;
CREATE TABLE attachment_receipts (
 agent_id TEXT NOT NULL REFERENCES agents(agent_id) ON DELETE CASCADE,
 request_id TEXT NOT NULL,
 payload_hash TEXT NOT NULL,
 message_json TEXT NOT NULL CHECK(length(CAST(message_json AS BLOB)) <= 98304),
 action TEXT NOT NULL CHECK(action IN ('prompt','steer')),
 delivery TEXT NOT NULL CHECK(delivery IN ('prepared','held','claimed','writing','withdrawing','submitted','released','failed','unknown')),
 outcome TEXT NOT NULL DEFAULT '',
 dismissed INTEGER NOT NULL DEFAULT 0 CHECK(dismissed IN (0,1)),
 updated_at TEXT NOT NULL,
 assignment_task_id TEXT NOT NULL DEFAULT '',
 source_agent_id TEXT NOT NULL DEFAULT '',
 recovery_attempt_id TEXT NOT NULL DEFAULT '',
 recovery_attempt_hash TEXT NOT NULL DEFAULT '',
 claimed_task_id TEXT NOT NULL DEFAULT '',
 quota_chain_id TEXT NOT NULL DEFAULT '',
 origin_task_id TEXT NOT NULL DEFAULT '',
 origin_question TEXT NOT NULL DEFAULT '',
 queue_generation TEXT NOT NULL DEFAULT '',
 queue_entry_id TEXT NOT NULL DEFAULT '',
 queue_order INTEGER NOT NULL DEFAULT 0,
 revision INTEGER NOT NULL DEFAULT 0,
 after_seq INTEGER NOT NULL DEFAULT 0,
 original_json TEXT NOT NULL DEFAULT '' CHECK(length(CAST(original_json AS BLOB)) <= 98304),
 edit_request_id TEXT NOT NULL DEFAULT '',
 edit_payload_hash TEXT NOT NULL DEFAULT '',
 claim_turn_id TEXT NOT NULL DEFAULT '',
 index_pending INTEGER NOT NULL DEFAULT 0 CHECK(index_pending IN (0,1)),
 release_reason TEXT NOT NULL DEFAULT '',
 manual_admission_request_id TEXT NOT NULL DEFAULT '',
 handoff_token TEXT NOT NULL DEFAULT '',
 handoff_expires_at TEXT NOT NULL DEFAULT '',
 handoff_settled_token TEXT NOT NULL DEFAULT '',
 PRIMARY KEY(agent_id,request_id)
);`); err != nil {
		return err
	}
	if existing > 0 {
		if _, err := tx.Exec(`INSERT INTO attachment_receipts(` + attachmentReceiptsV89Columns + `) SELECT ` + attachmentReceiptsV89Columns + ` FROM attachment_receipts_v89`); err != nil {
			return err
		}
	}
	_, err := tx.Exec(`DROP TABLE attachment_receipts_v89;
CREATE INDEX idx_attachment_recovery ON attachment_receipts(agent_id,updated_at)
WHERE delivery IN ('released','failed') AND dismissed = 0;
CREATE INDEX idx_chat_queue ON attachment_receipts(agent_id,queue_order) WHERE queue_entry_id <> '';
CREATE TABLE IF NOT EXISTS chat_queue_admissions (
 agent_id TEXT NOT NULL,
 request_id TEXT NOT NULL CHECK(length(CAST(request_id AS BLOB)) BETWEEN 1 AND 128),
 head_request_id TEXT NOT NULL,
 held_id TEXT NOT NULL,
 revision INTEGER NOT NULL,
 created_at TEXT NOT NULL,
 PRIMARY KEY(agent_id,request_id)
);
CREATE TABLE IF NOT EXISTS draft_send_decisions (
 agent_id TEXT NOT NULL,
 request_id TEXT NOT NULL CHECK(length(CAST(request_id AS BLOB)) BETWEEN 1 AND 128),
 decision TEXT NOT NULL CHECK(decision IN ('accepted','refused')),
 reason TEXT NOT NULL DEFAULT '',
 created_at TEXT NOT NULL,
 PRIMARY KEY(agent_id,request_id)
);`)
	return err
}
