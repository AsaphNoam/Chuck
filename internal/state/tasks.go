package state

import (
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"
)

// Task states (FS-16 §3). Only these values are ever written.
const (
	TaskArmed            = "armed"
	TaskReady            = "ready"
	TaskStarting         = "starting"
	TaskRunning          = "running"
	TaskWaiting          = "waiting"
	TaskInterrupted      = "interrupted"
	TaskFinished         = "finished"
	TaskDependencyFailed = "dependency_failed"
)

// Task outcomes (FS-16.R3). An agent or a person may record the first three;
// cancelled is host-written only.
const (
	OutcomeSuccess   = "success"
	OutcomeFailure   = "failure"
	OutcomeBlocked   = "blocked"
	OutcomeCancelled = "cancelled"
)

// Arm kinds and states (FS-16.R5, §3).
const (
	ArmWorkResult = "work_result"
	ArmSignal     = "signal"
	ArmTime       = "time"

	ArmUnsatisfied   = "unsatisfied"
	ArmSatisfied     = "satisfied"
	ArmUnsatisfiable = "unsatisfiable"
)

// Result and target source kinds. A work result is keyed by these two together
// (TS-10.R8), and an arm names the same pair.
const (
	SourceTask        = "task"
	SourcePipelineRun = "pipeline_run"

	TargetAgent  = "agent"
	TargetLaunch = "launch"
	// TargetThinkTank is the pipeline-managed room-backed stage task. Only the
	// stage transaction creates it; it has no assignee, handle or task slot
	// (TS-10.R38).
	TargetThinkTank = "think_tank"
)

// Runtime claim kinds (FS-16.R4). Only created and woke are stopped when the
// task finishes; a borrowed runtime belongs to someone else.
const (
	ClaimCreated  = "created"
	ClaimWoke     = "woke"
	ClaimBorrowed = "borrowed"
)

// ErrTaskConflict is returned when a compare-and-set loses to a newer revision.
var ErrTaskConflict = errors.New("state: task revision conflict")

// ErrTaskCycle is returned when an arm set would make the graph cyclic, name its
// own task, or name an unknown or cross-project prerequisite (FS-16.R15).
var ErrTaskCycle = errors.New("state: task arms would create a cycle")

// ErrTaskArmSource is returned when an arm names a prerequisite that does not
// exist or belongs to another project.
var ErrTaskArmSource = errors.New("state: task arm names an unusable source")

// ErrTaskStartTime refuses a time arm that is missing its instant, is not in the
// future, or is a task's second time arm (FS-16.R51, TS-10.R55).
var ErrTaskStartTime = errors.New("state: invalid start time")

// ErrTaskAttachmentReference is returned when an attachment names a context
// reference that does not exist.
var ErrTaskAttachmentReference = errors.New("state: unknown context reference")

// ErrWorkResultRecorded is returned when a source already registered a result.
// Registrations are immutable (TS-10.R8).
var ErrWorkResultRecorded = errors.New("state: work result already registered")

// taskRunOpenClause is the single inherited-closure fence shared by every
// mutation that makes an existing task executable again: admission, retry,
// re-arm, and waking a settled waiter. Creation checks the same rule, but a
// child that was already ready, or a watch that fires later, reaches execution
// through these paths instead — so a stage completion or a Stop that only fenced
// creation still let escaped work start (TS-09.R42, TS-10.R29/R32, INV §2/§5).
//
// It is a WHERE-clause fragment correlated to the `tasks` row the statement is
// already selecting or updating, so it binds no extra argument and the check
// runs inside each writer's own statement rather than as a separate read a
// concurrent Stop can pass between. A task with no pipeline lineage matches
// nothing here and is unaffected.
const taskRunOpenClause = `
  AND NOT EXISTS (
    SELECT 1 FROM task_lineage l
    JOIN pipeline_runs r ON r.run_id = l.pipeline_run_id
    LEFT JOIN pipeline_stage_tasks p
      ON p.run_id = l.pipeline_run_id AND p.stage_id = l.pipeline_stage_id
      AND p.attempt_number = CAST(l.creation_attempt_id AS INTEGER)
    WHERE l.task_id = tasks.task_id
      AND (r.state IN ('stopping', 'stopped', 'completed')
        OR p.state IS NULL OR p.state <> 'open'))`

// A closed pipeline's stale ready row cannot reserve a target ahead of live work.
var olderTaskRunOpenClause = strings.ReplaceAll(taskRunOpenClause, "tasks.task_id", "older.task_id")

// taskCapacityFreeClause is the one budget predicate every admission path
// shares. It counts each created/woke runtime claim whatever the task state, so
// a finished or yielding task still holds its slot until its release or yield
// actually completes (FS-16.R4/R21, TS-10.R17/R48). Bind ClaimCreated,
// ClaimWoke, then the budget.
const taskCapacityFreeClause = `(SELECT COUNT(*) FROM tasks AS live
    WHERE live.runtime_claim IN (?, ?)) < ?`

func taskRuntimeCapacityFree(db queryRower, budget int) (bool, error) {
	var free bool
	err := db.QueryRow(`SELECT `+taskCapacityFreeClause, ClaimCreated, ClaimWoke, budget).Scan(&free)
	return free, err
}

func (s *Store) TaskRuntimeCapacityFree(budget int) (bool, error) {
	return taskRuntimeCapacityFree(s.db, budget)
}

// TaskWaitingForRuntimeSlot reports a current blocker for a ready task. It
// shares admission's capacity accounting and excludes already-running targets.
func (s *Store) TaskWaitingForRuntimeSlot(task Task, budget int) (bool, error) {
	var waiting bool
	err := s.db.QueryRow(`SELECT EXISTS (
		SELECT 1 FROM tasks
		WHERE task_id = ? AND revision = ? AND state = ?
		  AND NOT EXISTS (SELECT 1 FROM running
		    WHERE agent_id = COALESCE(NULLIF(tasks.assigned_agent_id, ''), tasks.target_agent_id))
		  AND NOT (`+taskCapacityFreeClause+`)
	)`, task.TaskID, task.Revision, TaskReady, ClaimCreated, ClaimWoke, budget).Scan(&waiting)
	return waiting, err
}

// ErrTaskRunClosed refuses new descendant work after its inherited pipeline
// stage/run closure fence has committed.
var ErrTaskRunClosed = errors.New("state: governing pipeline run or stage is closed")

// Task is one durable unit of dependent work (FS-16.R1).
type Task struct {
	TaskID      string `json:"task_id"`
	Project     string `json:"project"`
	DisplayName string `json:"display_name"`
	Instruction string `json:"instruction"`

	TargetKind    string `json:"target_kind"`
	TargetAgentID string `json:"target_agent_id,omitempty"`
	Role          string `json:"role,omitempty"`
	Backend       string `json:"backend,omitempty"`
	Model         string `json:"model,omitempty"`
	// Effort is the explicitly requested reasoning level for the agent this task
	// launches (FS-16.R27). Empty means unrequested, so launch composition
	// resolves the level exactly as it does for any other launch (FS-09.R41).
	Effort string `json:"effort,omitempty"`
	Fast   bool   `json:"fast"`
	// Group is the project-scoped dashboard group the launched agent joins
	// (FS-16.R50); empty launches it ungrouped.
	Group string `json:"group,omitempty"`

	State           string `json:"state"`
	Outcome         string `json:"outcome,omitempty"`
	OutcomeSource   string `json:"outcome_source,omitempty"`
	OutcomeSummary  string `json:"outcome_summary,omitempty"`
	OutcomeDetails  string `json:"outcome_details,omitempty"`
	AttentionReason string `json:"attention_reason,omitempty"`

	CreatedByKind       string `json:"created_by_kind"`
	CreatedByAgentID    string `json:"created_by_agent_id,omitempty"`
	CreatedByGeneration string `json:"created_by_generation,omitempty"`

	AssignedAgentID    string `json:"assigned_agent_id,omitempty"`
	AssignedGeneration string `json:"assigned_generation,omitempty"`
	RuntimeClaim       string `json:"runtime_claim,omitempty"`
	PendingRelease     bool   `json:"pending_release"`
	// ExecutionHandle identifies one confirmed execution attempt. It is not an
	// authority token: task ownership still comes from the bound MCP session.
	ExecutionHandle       string     `json:"execution_handle,omitempty"`
	ExecutionTurn         string     `json:"execution_turn,omitempty"`
	ContinuationPending   bool       `json:"continuation_pending"`
	PendingYield          bool       `json:"pending_yield"`
	WaitVersion           int        `json:"wait_version"`
	ResumeNeeded          bool       `json:"resume_needed"`
	CleanupPhase          string     `json:"cleanup_phase,omitempty"`
	CleanupEffectKey      string     `json:"cleanup_effect_key,omitempty"`
	CleanupFailureCount   int        `json:"cleanup_failure_count,omitempty"`
	CleanupFirstFailureAt *time.Time `json:"cleanup_first_failure_at,omitempty"`
	CleanupNextRetryAt    *time.Time `json:"cleanup_next_retry_at,omitempty"`
	CleanupLastError      string     `json:"cleanup_last_error,omitempty"`
	CleanupUnsafe         bool       `json:"cleanup_unsafe"`
	StartAttemptID        string     `json:"start_attempt_id,omitempty"`
	StartAttemptCount     int        `json:"start_attempt_count"`

	// ScheduleID and ScheduledFor link an occurrence task to the schedule that
	// created it; LateStart marks a time arm or occurrence observed after its
	// five-minute on-time window with Run only on time off (FS-16.R52–R53).
	ScheduleID   string     `json:"schedule_id,omitempty"`
	ScheduledFor *time.Time `json:"scheduled_for,omitempty"`
	LateStart    bool       `json:"late_start"`

	Revision int `json:"revision"`

	ReadyAt        *time.Time `json:"ready_at,omitempty"`
	StartClaimedAt *time.Time `json:"start_claimed_at,omitempty"`
	CreatedAt      time.Time  `json:"created_at"`
	UpdatedAt      time.Time  `json:"updated_at"`
	StartedAt      *time.Time `json:"started_at,omitempty"`
	FinishedAt     *time.Time `json:"finished_at,omitempty"`

	Arms    []TaskArm         `json:"arms"`
	Lineage TaskLineage       `json:"lineage,omitempty"`
	Outputs map[string]string `json:"outputs,omitempty"`

	// RetryEligible projects the same eligibility RetryTask enforces (FS-16.R23,
	// R25) onto the task JSON, computed by ReadTask/ListTasks once Arms are
	// loaded. It is the single authority for whether Retry can succeed; nothing
	// else may restate this condition (INV §2).
	RetryEligible bool `json:"retry_eligible"`
}

// TaskArm is one prerequisite. Every arm of a task must be satisfied before it
// becomes ready — a conjunction, with no OR, quorum, or negation (FS-16.R5).
type TaskArm struct {
	ArmID  string `json:"arm_id"`
	TaskID string `json:"task_id"`
	Kind   string `json:"kind"`

	SourceKind string `json:"source_kind,omitempty"`
	SourceID   string `json:"source_id,omitempty"`
	SignalName string `json:"signal_name,omitempty"`

	// SatisfyingOutcomes is the non-empty outcome set that satisfies a
	// work_result arm. It is stored sorted and comma-separated so the closed
	// vocabulary stays greppable in the database.
	SatisfyingOutcomes []string `json:"satisfying_outcomes,omitempty"`

	// DueAt and OnTimeOnly belong to a time arm only (FS-16.R51–R52).
	DueAt      *time.Time `json:"due_at,omitempty"`
	OnTimeOnly bool       `json:"on_time_only,omitempty"`

	State       string     `json:"state"`
	SatisfiedAt *time.Time `json:"satisfied_at,omitempty"`
}

// TaskAttachment binds a canonical context reference to a task with its own
// bounded presentation. It holds no authorization of its own (TS-10.R12).
type TaskAttachment struct {
	TaskID       string    `json:"task_id"`
	ContextRefID string    `json:"context_ref_id"`
	Label        string    `json:"label,omitempty"`
	Description  string    `json:"description,omitempty"`
	CreatedAt    time.Time `json:"created_at"`
}

// WorkResult is the normalized terminal outcome of one source, and the only
// thing arm evaluation reads (TS-10.R8).
type WorkResult struct {
	SourceKind string    `json:"source_kind"`
	SourceID   string    `json:"source_id"`
	Outcome    string    `json:"outcome"`
	RawLabel   string    `json:"raw_label,omitempty"`
	Summary    string    `json:"summary,omitempty"`
	RecordedAt time.Time `json:"recorded_at"`
}

// migrateTasks creates the dependent-work rows (TS-10.R16). No backfill: nothing
// existed before this table. Agent, pipeline-run, and context-reference ids are
// logical references without cascades, so deleting an agent, a run, or a
// reference never deletes task history and deleting a task never reaches into
// any of them.
func migrateTasks(tx *sql.Tx) error {
	if _, err := tx.Exec(`
CREATE TABLE tasks (
  task_id               TEXT PRIMARY KEY,
  project               TEXT NOT NULL,
  display_name          TEXT NOT NULL,
  instruction           TEXT NOT NULL,
  target_kind           TEXT NOT NULL,
  target_agent_id       TEXT NOT NULL DEFAULT '',
  role                  TEXT NOT NULL DEFAULT '',
  backend               TEXT NOT NULL DEFAULT '',
  model                 TEXT NOT NULL DEFAULT '',
  state                 TEXT NOT NULL,
  outcome               TEXT NOT NULL DEFAULT '',
  outcome_source        TEXT NOT NULL DEFAULT '',
  outcome_summary       TEXT NOT NULL DEFAULT '',
  outcome_details       TEXT NOT NULL DEFAULT '',
  attention_reason      TEXT NOT NULL DEFAULT '',
  created_by_kind       TEXT NOT NULL,
  created_by_agent_id   TEXT NOT NULL DEFAULT '',
  created_by_generation TEXT NOT NULL DEFAULT '',
  assigned_agent_id     TEXT,
  assigned_generation   TEXT NOT NULL DEFAULT '',
  runtime_claim         TEXT NOT NULL DEFAULT '',
  pending_release       INTEGER NOT NULL DEFAULT 0,
  start_attempt_id      TEXT NOT NULL DEFAULT '',
  start_attempt_count   INTEGER NOT NULL DEFAULT 0,
  revision              INTEGER NOT NULL DEFAULT 1,
  ready_at              TEXT,
  start_claimed_at      TEXT,
  created_at            TEXT NOT NULL,
  updated_at            TEXT NOT NULL,
  started_at            TEXT,
  finished_at           TEXT
);
-- FS-16.R2's "one active task per agent" is a database guarantee, not a
-- scheduling accident: the exclusive lifecycle claim is released after each
-- transition and cannot hold it (TS-10.R18).
CREATE UNIQUE INDEX idx_tasks_active_assignee
  ON tasks(assigned_agent_id)
  WHERE assigned_agent_id IS NOT NULL AND state IN ('starting', 'running');
-- The dispatcher admits ready work in the order it became ready (FS-16.R7).
CREATE INDEX idx_tasks_ready ON tasks(state, ready_at, task_id);
CREATE INDEX idx_tasks_project ON tasks(project, created_at DESC, task_id);

CREATE TABLE task_arms (
  arm_id              TEXT PRIMARY KEY,
  task_id             TEXT NOT NULL REFERENCES tasks(task_id) ON DELETE CASCADE,
  kind                TEXT NOT NULL,
  source_kind         TEXT NOT NULL DEFAULT '',
  source_id           TEXT NOT NULL DEFAULT '',
  satisfying_outcomes TEXT NOT NULL DEFAULT '',
  signal_name         TEXT NOT NULL DEFAULT '',
  state               TEXT NOT NULL,
  satisfied_at        TEXT
);
-- Evaluation is event-driven: a committed registration or fired signal looks up
-- only the arms that name that source (TS-10.R3).
CREATE INDEX idx_task_arms_source ON task_arms(source_kind, source_id, state);
CREATE INDEX idx_task_arms_signal ON task_arms(signal_name, state);
CREATE INDEX idx_task_arms_task ON task_arms(task_id);

CREATE TABLE task_attachments (
  task_id        TEXT NOT NULL REFERENCES tasks(task_id) ON DELETE CASCADE,
  context_ref_id TEXT NOT NULL,
  label          TEXT NOT NULL DEFAULT '',
  description    TEXT NOT NULL DEFAULT '',
  created_at     TEXT NOT NULL,
  PRIMARY KEY (task_id, context_ref_id)
);

CREATE TABLE work_results (
  source_kind TEXT NOT NULL,
  source_id   TEXT NOT NULL,
  outcome     TEXT NOT NULL,
  raw_label   TEXT NOT NULL DEFAULT '',
  summary     TEXT NOT NULL DEFAULT '',
  recorded_at TEXT NOT NULL,
  PRIMARY KEY (source_kind, source_id)
);

-- The dependency activation kind keys one pending row per (agent_id, source_id)
-- rather than mail's one per agent (TS-10.R5).
ALTER TABLE activations ADD COLUMN source_id TEXT NOT NULL DEFAULT '';
CREATE UNIQUE INDEX idx_activations_pending_dependency
  ON activations(agent_id, source_id)
  WHERE state = 'pending' AND kind = 'dependency';
`); err != nil {
		return fmt.Errorf("state: create tasks: %w", err)
	}
	return nil
}

// NewTaskID mints a durable opaque task id. A display name never substitutes.
func (s *Store) NewTaskID() (string, error) {
	for i := 0; i < 10; i++ {
		var bytes [8]byte
		if _, err := rand.Read(bytes[:]); err != nil {
			return "", fmt.Errorf("state: mint task id: %w", err)
		}
		id := "tk_" + hex.EncodeToString(bytes[:])
		var exists int
		err := s.db.QueryRow(`SELECT 1 FROM tasks WHERE task_id = ?`, id).Scan(&exists)
		if errors.Is(err, sql.ErrNoRows) {
			return id, nil
		}
		if err != nil {
			return "", fmt.Errorf("state: check task id collision: %w", err)
		}
	}
	return "", errors.New("state: could not mint unique task id")
}

// insertTaskRowTx writes one task row inside a transaction the caller already
// owns. It is the single persistence shape for a task: the pipeline's atomic
// run/stage writes cannot call a public create — that would open a nested
// transaction and apply creation-time closure and lineage rules that do not
// belong to a server-composed stage task — but they must not re-spell these
// columns either, or the next schema change silently misses some of them
// (INV §2, TS-09.R37).
//
// Lifecycle fields stay the caller's: state, revision, timestamps, ready time
// and creator provenance are exactly what differs between a standing stage task,
// its armed coordinator, an armed replacement successor, and an ordinary create.
func insertTaskRowTx(tx *sql.Tx, task Task) error {
	if _, err := tx.Exec(`
INSERT INTO tasks(task_id, project, display_name, instruction, target_kind, target_agent_id,
  role, backend, model, effort, fast, group_name, state, attention_reason, created_by_kind, created_by_agent_id,
  created_by_generation, schedule_id, scheduled_for, late_start, revision, ready_at, created_at, updated_at)
VALUES(?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		task.TaskID, task.Project, task.DisplayName, task.Instruction, task.TargetKind,
		task.TargetAgentID, task.Role, task.Backend, task.Model, task.Effort, task.Fast, task.Group, task.State,
		task.AttentionReason, task.CreatedByKind, task.CreatedByAgentID, task.CreatedByGeneration,
		task.ScheduleID, formatOptionalTime(task.ScheduledFor), task.LateStart,
		task.Revision, formatOptionalTime(task.ReadyAt), formatTime(task.CreatedAt),
		formatTime(task.UpdatedAt)); err != nil {
		return fmt.Errorf("state: insert task: %w", err)
	}
	return nil
}

// CreateTaskWithAttachments creates the task, its graph, and its context
// attachments in one transaction. An agent creator's direct grants are checked
// by that same transaction, so a revocation cannot slip between authorization
// and insertion (FS-16.R10/R12, TS-10.R12, INV §5/§15). It rejects a cycle, a
// self-reference, and an unknown or cross-project prerequisite inside that
// transaction so two concurrent writers cannot interleave into a cycle
// (TS-10.R9, FS-16.R15). A rejected create mutates nothing.
func (s *Store) CreateTaskWithAttachments(task Task, attachments []TaskAttachment, creatorAgentID string) (Task, error) {
	tx, err := s.db.Begin()
	if err != nil {
		return Task{}, fmt.Errorf("state: begin create task: %w", err)
	}
	defer tx.Rollback()

	var inherited *TaskLineage
	if task.CreatedByKind == "agent" && task.CreatedByAgentID != "" {
		var lineage TaskLineage
		var created string
		err := tx.QueryRow(`
SELECT l.task_id, l.parent_task_id, l.pipeline_run_id, l.pipeline_stage_id, l.creation_attempt_id, l.created_at
FROM tasks parent JOIN task_lineage l ON l.task_id = parent.task_id
WHERE parent.assigned_agent_id = ? AND parent.assigned_generation = ?
  AND parent.state IN (?, ?)
ORDER BY parent.updated_at DESC LIMIT 1`, task.CreatedByAgentID, task.CreatedByGeneration, TaskRunning, TaskWaiting).
			Scan(&lineage.TaskID, &lineage.ParentTaskID, &lineage.PipelineRunID, &lineage.PipelineStageID, &lineage.CreationAttemptID, &created)
		if err == nil {
			if lineage.CreatedAt, err = parseTime(created); err != nil {
				return Task{}, err
			}
			var runState, stageState string
			if err := tx.QueryRow(`SELECT r.state, p.state FROM pipeline_runs r JOIN pipeline_stage_tasks p ON p.run_id = r.run_id AND p.stage_id = ? AND p.attempt_number = CAST(? AS INTEGER) WHERE r.run_id = ?`, lineage.PipelineStageID, lineage.CreationAttemptID, lineage.PipelineRunID).Scan(&runState, &stageState); err != nil {
				return Task{}, ErrTaskRunClosed
			}
			if runState == "stopping" || runState == "stopped" || runState == "completed" || stageState != "open" {
				return Task{}, ErrTaskRunClosed
			}
			inherited = &lineage
		} else if !errors.Is(err, sql.ErrNoRows) {
			return Task{}, fmt.Errorf("state: read creator task lineage: %w", err)
		} else {
			// A room stage has no assigned agent. Its running attempt is the
			// authority for work created by a participant or judge, and the
			// captured generation/turn keeps later private work out of the run.
			err = tx.QueryRow(`
SELECT l.task_id, l.parent_task_id, l.pipeline_run_id, l.pipeline_stage_id,
       l.creation_attempt_id, l.created_at
FROM think_tank_attempts a
JOIN think_tanks room ON room.room_id = a.room_id
JOIN pipeline_stage_tasks p ON p.room_id = room.room_id
JOIN pipeline_runs r ON r.run_id = p.run_id
JOIN task_lineage l ON l.task_id = p.task_id
WHERE a.agent_id = ? AND a.generation = ? AND a.turn_id != ''
  AND a.state = 'running' AND room.origin_project = ? AND r.project = ?
  AND a.turn_id = (SELECT turn_id FROM turn_budget WHERE agent_id = a.agent_id ORDER BY rowid DESC LIMIT 1)
ORDER BY a.created_at DESC LIMIT 1`, task.CreatedByAgentID, task.CreatedByGeneration, task.Project, task.Project).
				Scan(&lineage.TaskID, &lineage.ParentTaskID, &lineage.PipelineRunID,
					&lineage.PipelineStageID, &lineage.CreationAttemptID, &created)
			if err == nil {
				if lineage.CreatedAt, err = parseTime(created); err != nil {
					return Task{}, err
				}
				var runState, stageState string
				if err := tx.QueryRow(`SELECT r.state, p.state FROM pipeline_runs r JOIN pipeline_stage_tasks p ON p.run_id = r.run_id AND p.task_id = ? WHERE r.run_id = ?`, lineage.TaskID, lineage.PipelineRunID).Scan(&runState, &stageState); err != nil {
					return Task{}, ErrTaskRunClosed
				}
				if runState == "stopping" || runState == "stopped" || runState == "completed" || stageState != "open" {
					return Task{}, ErrTaskRunClosed
				}
				inherited = &lineage
			} else if !errors.Is(err, sql.ErrNoRows) {
				return Task{}, fmt.Errorf("state: read room creator lineage: %w", err)
			}
		}
	}

	if inherited != nil {
		if err := placeRunTaskTx(tx, &task, inherited.PipelineRunID); err != nil {
			return Task{}, err
		}
	}
	now := timeNow()
	task.CreatedAt, task.UpdatedAt = now, now
	task.Revision = 1

	if err := validateTaskArms(tx, task, now); err != nil {
		return Task{}, err
	}
	stamped, err := stampArmsFromResults(tx, task.Arms, now)
	if err != nil {
		return Task{}, err
	}
	task.Arms = stamped
	task.State = initialTaskState(task.Arms)
	if task.State == TaskReady {
		task.ReadyAt = &now
	}
	if task.State == TaskDependencyFailed {
		task.AttentionReason = parkedAttentionReason
	}

	if err := insertTaskRowTx(tx, task); err != nil {
		return Task{}, err
	}
	if err := insertTaskArms(tx, task.TaskID, task.Arms); err != nil {
		return Task{}, err
	}
	if err := insertTaskAttachments(tx, task.TaskID, attachments, creatorAgentID, now); err != nil {
		return Task{}, err
	}
	if inherited != nil {
		if _, err := tx.Exec(`INSERT INTO task_lineage(task_id, parent_task_id, pipeline_run_id, pipeline_stage_id, creation_attempt_id, created_at) VALUES (?, ?, ?, ?, ?, ?)`, task.TaskID, inherited.TaskID, inherited.PipelineRunID, inherited.PipelineStageID, inherited.CreationAttemptID, formatTime(now)); err != nil {
			return Task{}, fmt.Errorf("state: insert inherited task lineage: %w", err)
		}
	}
	if err := tx.Commit(); err != nil {
		return Task{}, fmt.Errorf("state: commit create task: %w", err)
	}
	return s.ReadTask(task.TaskID)
}

// checkTaskAttachment is the one attachment check for tasks and schedules: the
// reference exists and an agent creator can already read it (FS-16.R10).
func checkTaskAttachment(tx *sql.Tx, refID, creatorAgentID string) error {
	var exists int
	if err := tx.QueryRow(`SELECT 1 FROM context_references WHERE context_ref_id = ?`, refID).Scan(&exists); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return ErrTaskAttachmentReference
		}
		return fmt.Errorf("state: read task context reference: %w", err)
	}
	if creatorAgentID == "" {
		return nil
	}
	authorized, err := contextReadAuthorized(tx, refID, creatorAgentID)
	if err != nil {
		return fmt.Errorf("state: authorize task context attachment: %w", err)
	}
	if !authorized {
		return ErrTaskNotAssigned
	}
	return nil
}

func insertTaskAttachments(tx *sql.Tx, taskID string, attachments []TaskAttachment, creatorAgentID string, now time.Time) error {
	for _, attachment := range attachments {
		if err := checkTaskAttachment(tx, attachment.ContextRefID, creatorAgentID); err != nil {
			return err
		}
		if _, err := tx.Exec(`INSERT INTO task_attachments(task_id, context_ref_id, label, description, created_at) VALUES(?, ?, ?, ?, ?)`, taskID, attachment.ContextRefID, attachment.Label, attachment.Description, formatTime(now)); err != nil {
			return fmt.Errorf("state: attach task context: %w", err)
		}
	}
	return nil
}

// initialTaskState is armed while any arm is unsatisfied and ready when every
// one is satisfied; a task with no arms is ready the moment it is created
// (FS-16.R5). Parking wins over readiness, because an unsatisfiable arm can
// never be repaired in place (FS-16.R8).
func initialTaskState(arms []TaskArm) string {
	ready := true
	for _, arm := range arms {
		switch arm.State {
		case ArmUnsatisfiable:
			return TaskDependencyFailed
		case ArmSatisfied:
		default:
			ready = false
		}
	}
	if ready {
		return TaskReady
	}
	return TaskArmed
}

// parkedAttentionReason is the one wording for a task held by a prerequisite
// that can never be satisfied, wherever that is decided.
const parkedAttentionReason = "a prerequisite can no longer be satisfied"

// stampArmsFromResults decides each new arm's state from the results already
// registered. A task armed on work that has already finished must not wait for
// an event that has already happened: it is ready, or parked, the moment it is
// created or re-armed (FS-16.R5, R8, R23).
func stampArmsFromResults(tx *sql.Tx, arms []TaskArm, now time.Time) ([]TaskArm, error) {
	stamped := make([]TaskArm, len(arms))
	copy(stamped, arms)
	for i := range stamped {
		if stamped[i].Kind != ArmWorkResult {
			stamped[i].State = ArmUnsatisfied
			continue
		}
		var outcome string
		err := tx.QueryRow(`SELECT outcome FROM work_results WHERE source_kind = ? AND source_id = ?`,
			stamped[i].SourceKind, stamped[i].SourceID).Scan(&outcome)
		if errors.Is(err, sql.ErrNoRows) {
			stamped[i].State = ArmUnsatisfied
			if stamped[i].SourceKind == SourceTask {
				parked, err := parkedTaskSource(tx, stamped[i].SourceID)
				if err != nil {
					return nil, err
				}
				if parked {
					stamped[i].State = ArmUnsatisfiable
				}
			}
			continue
		}
		if err != nil {
			return nil, fmt.Errorf("state: read registered result for arm: %w", err)
		}
		if containsString(stamped[i].SatisfyingOutcomes, outcome) {
			at := now
			stamped[i].State, stamped[i].SatisfiedAt = ArmSatisfied, &at
			continue
		}
		stamped[i].State = ArmUnsatisfiable
	}
	return stamped, nil
}

func insertTaskArms(tx *sql.Tx, taskID string, arms []TaskArm) error {
	for i, arm := range arms {
		if arm.ArmID == "" {
			arm.ArmID = fmt.Sprintf("%s_arm%02d", taskID, i)
		}
		if arm.State == "" {
			arm.State = ArmUnsatisfied
		}
		if _, err := tx.Exec(`
INSERT INTO task_arms(arm_id, task_id, kind, source_kind, source_id, satisfying_outcomes,
  signal_name, due_at, on_time_only, state, satisfied_at)
VALUES(?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			arm.ArmID, taskID, arm.Kind, arm.SourceKind, arm.SourceID,
			encodeOutcomeSet(arm.SatisfyingOutcomes), arm.SignalName, formatOptionalTime(arm.DueAt),
			arm.OnTimeOnly, arm.State, formatOptionalTime(arm.SatisfiedAt)); err != nil {
			return fmt.Errorf("state: insert task arm: %w", err)
		}
	}
	return nil
}

// validateTaskArms runs every graph check inside the caller's transaction so a
// concurrent writer cannot slip a back edge in between the check and the write.
func validateTaskArms(tx *sql.Tx, task Task, now time.Time) error {
	timeArms := 0
	for _, arm := range task.Arms {
		if arm.Kind == ArmTime {
			timeArms++
			switch {
			case timeArms > 1:
				return fmt.Errorf("%w: a task can wait for only one start time", ErrTaskStartTime)
			case arm.DueAt == nil:
				return fmt.Errorf("%w: time arm has no start time", ErrTaskStartTime)
			case !arm.DueAt.After(now):
				return fmt.Errorf("%w: start time is not in the future", ErrTaskStartTime)
			}
			continue
		}
		if arm.Kind == ArmSignal {
			if arm.SignalName == "" {
				return fmt.Errorf("%w: signal arm has no name", ErrTaskArmSource)
			}
			continue
		}
		if len(arm.SatisfyingOutcomes) == 0 {
			return fmt.Errorf("%w: work_result arm has no satisfying outcome", ErrTaskArmSource)
		}
		if arm.SourceID == task.TaskID {
			return fmt.Errorf("%w: task names itself", ErrTaskCycle)
		}
		switch arm.SourceKind {
		case SourceTask:
			var project string
			err := tx.QueryRow(`SELECT project FROM tasks WHERE task_id = ?`, arm.SourceID).Scan(&project)
			if errors.Is(err, sql.ErrNoRows) {
				return fmt.Errorf("%w: no such prerequisite task %q", ErrTaskArmSource, arm.SourceID)
			}
			if err != nil {
				return fmt.Errorf("state: read prerequisite task: %w", err)
			}
			if project != task.Project {
				return fmt.Errorf("%w: prerequisite task is in another project", ErrTaskArmSource)
			}
		case SourcePipelineRun:
			var project string
			err := tx.QueryRow(`SELECT project FROM pipeline_runs WHERE run_id = ?`, arm.SourceID).Scan(&project)
			if errors.Is(err, sql.ErrNoRows) {
				return fmt.Errorf("%w: no such pipeline run %q", ErrTaskArmSource, arm.SourceID)
			}
			if err != nil {
				return fmt.Errorf("state: read prerequisite run: %w", err)
			}
			if project != task.Project {
				return fmt.Errorf("%w: pipeline run is in another project", ErrTaskArmSource)
			}
		default:
			return fmt.Errorf("%w: unknown arm source kind %q", ErrTaskArmSource, arm.SourceKind)
		}
	}
	return reachabilityAllows(tx, task)
}

// reachabilityAllows walks forward from every task prerequisite: if this task is
// already reachable from one of them, adding the arm closes a loop. Only task
// arms can form one — a pipeline run and a signal are never dependents.
func reachabilityAllows(tx *sql.Tx, task Task) error {
	seen := map[string]bool{}
	var frontier []string
	for _, arm := range task.Arms {
		if arm.Kind == ArmWorkResult && arm.SourceKind == SourceTask {
			frontier = append(frontier, arm.SourceID)
		}
	}
	for len(frontier) > 0 {
		id := frontier[0]
		frontier = frontier[1:]
		if id == task.TaskID {
			return ErrTaskCycle
		}
		if seen[id] {
			continue
		}
		seen[id] = true
		rows, err := tx.Query(`
SELECT source_id FROM task_arms
WHERE task_id = ? AND kind = ? AND source_kind = ?`, id, ArmWorkResult, SourceTask)
		if err != nil {
			return fmt.Errorf("state: walk task arms: %w", err)
		}
		var next []string
		for rows.Next() {
			var sourceID string
			if err := rows.Scan(&sourceID); err != nil {
				rows.Close()
				return fmt.Errorf("state: scan task arm source: %w", err)
			}
			next = append(next, sourceID)
		}
		if err := rows.Err(); err != nil {
			rows.Close()
			return fmt.Errorf("state: iterate task arms: %w", err)
		}
		rows.Close()
		frontier = append(frontier, next...)
	}
	return nil
}

// ReadTask returns one task with its arms, oldest arm first.
func (s *Store) ReadTask(taskID string) (Task, error) {
	task, err := scanTask(s.db.QueryRow(taskSelect+` WHERE task_id = ?`, taskID))
	if errors.Is(err, sql.ErrNoRows) {
		return Task{}, ErrNotFound
	}
	if err != nil {
		return Task{}, err
	}
	arms, err := s.readTaskArms(taskID)
	if err != nil {
		return Task{}, err
	}
	task.Arms = arms
	return s.hydrateTask(task)
}

func (s *Store) hydrateTask(task Task) (Task, error) {
	task.RetryEligible = retryEligible(task)
	outputs, err := s.ReadTaskResultOutputs(task.TaskID)
	if err != nil {
		return Task{}, err
	}
	task.Outputs = outputs
	lineage, err := s.ReadTaskLineage(task.TaskID)
	if err == nil {
		task.Lineage = lineage
	} else if !errors.Is(err, ErrNotFound) {
		return Task{}, err
	}
	return task, nil
}

// ListTasks returns a project's tasks newest first, each with its arms.
func (s *Store) ListTasks(project string) ([]Task, error) {
	rows, err := s.db.Query(taskSelect+` WHERE project = ? ORDER BY created_at DESC, task_id`, project)
	if err != nil {
		return nil, fmt.Errorf("state: list tasks: %w", err)
	}
	defer rows.Close()
	tasks := []Task{}
	for rows.Next() {
		task, err := scanTask(rows)
		if err != nil {
			return nil, err
		}
		tasks = append(tasks, task)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("state: iterate tasks: %w", err)
	}
	for i := range tasks {
		arms, err := s.readTaskArms(tasks[i].TaskID)
		if err != nil {
			return nil, err
		}
		tasks[i].Arms = arms
		tasks[i], err = s.hydrateTask(tasks[i])
		if err != nil {
			return nil, err
		}
	}
	return tasks, nil
}

// ListAttentionTasks returns, across projects, the tasks the phone's Home can
// show: those needing a person or in motion, plus those finished after since.
// It is bounded and unhydrated — Home needs only the row (TS-13.R10, INV §16).
func (s *Store) ListAttentionTasks(since time.Time, limit int) ([]Task, error) {
	tasks := []Task{}
	queries := []struct {
		where string
		args  []any
	}{
		{`state IN (?, ?) ORDER BY updated_at ASC, task_id LIMIT ?`, []any{TaskInterrupted, TaskDependencyFailed, limit}},
		{`state IN (?, ?, ?) ORDER BY updated_at DESC, task_id LIMIT ?`, []any{TaskStarting, TaskRunning, TaskWaiting, limit}},
		{`state = ? AND updated_at > ? ORDER BY updated_at DESC, task_id LIMIT ?`, []any{TaskFinished, formatTime(since), limit}},
	}
	for _, query := range queries {
		rows, err := s.db.Query(taskSelect+` WHERE `+query.where, query.args...)
		if err != nil {
			return nil, fmt.Errorf("state: list attention tasks: %w", err)
		}
		for rows.Next() {
			task, err := scanTask(rows)
			if err != nil {
				rows.Close()
				return nil, err
			}
			tasks = append(tasks, task)
		}
		err = rows.Err()
		rows.Close()
		if err != nil {
			return nil, fmt.Errorf("state: iterate attention tasks: %w", err)
		}
	}
	return tasks, nil
}

// ListTasksForPipelineRun follows durable lineage rather than creator identity,
// so a reused orchestrator cannot pull unrelated work into run cleanup.
// ListPipelineCleanupMembers returns one bounded page of the tasks a cleanup
// pass owns, ordered by task id so the caller can keyset-page the whole set with
// the last id it saw. A long run's lineage is unbounded, so cleanup never loads
// it whole (TS-09.R42, INV §16).
//
// An empty stageID scopes the page to the entire run, which is what a Stop
// cleans up. A stage id and attempt scope it to that one stage attempt: a
// descendant inherits its creator's stage id and attempt, so this is exactly the
// work that stage brought into being and nothing from an earlier or later one.
func (s *Store) ListPipelineCleanupMembers(runID, stageID, attempt, afterTaskID string, limit int) ([]Task, error) {
	if limit <= 0 {
		limit = 32
	}
	rows, err := s.db.Query(taskSelect+` WHERE EXISTS (
SELECT 1 FROM task_lineage l
WHERE l.task_id = tasks.task_id AND l.pipeline_run_id = ?
  AND (? = '' OR (l.pipeline_stage_id = ? AND l.creation_attempt_id = ?))
) AND tasks.task_id > ? ORDER BY tasks.task_id LIMIT ?`,
		runID, stageID, stageID, attempt, afterTaskID, limit)
	if err != nil {
		return nil, fmt.Errorf("state: list pipeline cleanup members: %w", err)
	}
	defer rows.Close()
	out := []Task{}
	for rows.Next() {
		task, err := scanTask(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, task)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("state: iterate pipeline cleanup members: %w", err)
	}
	// Deliberately not hydrated: cleanup reads lifecycle columns only, and
	// per-task output/lineage reads would re-introduce the per-member query
	// amplification paging exists to avoid.
	return out, nil
}

// ListTasksForPipelineRun returns a run's task history, oldest first, bounded by
// limit. A long run's descendant history is unbounded, so the caller states how
// much of it it is prepared to carry (TS-09.R28, INV §16).
func (s *Store) ListTasksForPipelineRun(runID string, limit int) ([]Task, error) {
	if limit <= 0 {
		limit = 200
	}
	rows, err := s.db.Query(taskSelect+` WHERE EXISTS (
SELECT 1 FROM task_lineage l WHERE l.task_id = tasks.task_id AND l.pipeline_run_id = ?
) ORDER BY created_at, task_id LIMIT ?`, runID, limit)
	if err != nil {
		return nil, fmt.Errorf("state: list pipeline run tasks: %w", err)
	}
	defer rows.Close()
	out := []Task{}
	for rows.Next() {
		task, err := scanTask(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, task)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("state: iterate pipeline run tasks: %w", err)
	}
	return out, nil
}

// ListTasksCreatedBy returns at most limit tasks created by one agent in one
// project, newest first. It is the bounded control-plane query for an agent's
// own work; ListTasks remains the person-facing project view.
func (s *Store) ListTasksCreatedBy(project, agentID string, limit int) ([]Task, error) {
	rows, err := s.db.Query(taskSelect+` WHERE project = ? AND created_by_kind = ? AND created_by_agent_id = ?
ORDER BY created_at DESC, task_id LIMIT ?`, project, "agent", agentID, limit)
	if err != nil {
		return nil, fmt.Errorf("state: list creator tasks: %w", err)
	}
	defer rows.Close()
	tasks := []Task{}
	for rows.Next() {
		task, err := scanTask(rows)
		if err != nil {
			return nil, err
		}
		tasks = append(tasks, task)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("state: iterate creator tasks: %w", err)
	}
	for i := range tasks {
		arms, err := s.readTaskArms(tasks[i].TaskID)
		if err != nil {
			return nil, err
		}
		tasks[i].Arms = arms
		tasks[i], err = s.hydrateTask(tasks[i])
		if err != nil {
			return nil, err
		}
	}
	return tasks, nil
}

func (s *Store) readTaskArms(taskID string) ([]TaskArm, error) {
	rows, err := s.db.Query(`
SELECT arm_id, task_id, kind, source_kind, source_id, satisfying_outcomes, signal_name,
  due_at, on_time_only, state, satisfied_at
FROM task_arms WHERE task_id = ? ORDER BY arm_id`, taskID)
	if err != nil {
		return nil, fmt.Errorf("state: list task arms: %w", err)
	}
	defer rows.Close()
	arms := []TaskArm{}
	for rows.Next() {
		var arm TaskArm
		var outcomes string
		var dueAt, satisfiedAt sql.NullString
		if err := rows.Scan(&arm.ArmID, &arm.TaskID, &arm.Kind, &arm.SourceKind, &arm.SourceID,
			&outcomes, &arm.SignalName, &dueAt, &arm.OnTimeOnly, &arm.State, &satisfiedAt); err != nil {
			return nil, fmt.Errorf("state: scan task arm: %w", err)
		}
		arm.SatisfyingOutcomes = decodeOutcomeSet(outcomes)
		t, err := parseOptionalTime(satisfiedAt)
		if err != nil {
			return nil, wrapTimeErr("task arm satisfied_at", err)
		}
		arm.SatisfiedAt = t
		if arm.DueAt, err = parseOptionalTime(dueAt); err != nil {
			return nil, wrapTimeErr("task arm due_at", err)
		}
		arms = append(arms, arm)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("state: iterate task arms: %w", err)
	}
	return arms, nil
}

const taskSelect = `
SELECT task_id, project, display_name, instruction, target_kind, target_agent_id, role, backend,
  model, effort, fast, group_name, state, outcome, outcome_source, outcome_summary, outcome_details, attention_reason,
  created_by_kind, created_by_agent_id, created_by_generation, assigned_agent_id,
  assigned_generation, runtime_claim, pending_release, execution_handle, continuation_pending,
  pending_yield, wait_version, resume_needed, execution_turn, cleanup_phase, cleanup_effect_key,
  cleanup_failure_count, cleanup_first_failure_at, cleanup_next_retry_at, cleanup_last_error,
  cleanup_unsafe,
  start_attempt_id, start_attempt_count, schedule_id, scheduled_for, late_start,
  revision, ready_at, ready_order, start_claimed_at, created_at, updated_at, started_at, finished_at
FROM tasks`

func scanTask(row rowScanner) (Task, error) {
	var t Task
	var assignedAgentID sql.NullString
	var pendingRelease, continuationPending, pendingYield, resumeNeeded, cleanupUnsafe, lateStart int
	var readyAt, startClaimedAt, startedAt, finishedAt, cleanupFirstFailureAt, cleanupNextRetryAt, scheduledFor sql.NullString
	var createdAt, updatedAt string
	var readyOrder int64 // paged through ReadyTaskCursor
	if err := row.Scan(&t.TaskID, &t.Project, &t.DisplayName, &t.Instruction, &t.TargetKind,
		&t.TargetAgentID, &t.Role, &t.Backend, &t.Model, &t.Effort, &t.Fast, &t.Group, &t.State, &t.Outcome, &t.OutcomeSource,
		&t.OutcomeSummary, &t.OutcomeDetails, &t.AttentionReason, &t.CreatedByKind,
		&t.CreatedByAgentID, &t.CreatedByGeneration, &assignedAgentID, &t.AssignedGeneration,
		&t.RuntimeClaim, &pendingRelease, &t.ExecutionHandle, &continuationPending, &pendingYield,
		&t.WaitVersion, &resumeNeeded, &t.ExecutionTurn, &t.CleanupPhase, &t.CleanupEffectKey,
		&t.CleanupFailureCount, &cleanupFirstFailureAt, &cleanupNextRetryAt, &t.CleanupLastError,
		&cleanupUnsafe,
		&t.StartAttemptID, &t.StartAttemptCount, &t.ScheduleID, &scheduledFor, &lateStart, &t.Revision,
		&readyAt, &readyOrder, &startClaimedAt, &createdAt, &updatedAt, &startedAt, &finishedAt); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return Task{}, err
		}
		return Task{}, fmt.Errorf("state: scan task: %w", err)
	}
	t.AssignedAgentID = assignedAgentID.String
	t.PendingRelease = pendingRelease != 0
	t.ContinuationPending = continuationPending != 0
	t.PendingYield = pendingYield != 0
	t.ResumeNeeded = resumeNeeded != 0
	t.CleanupUnsafe = cleanupUnsafe != 0
	t.LateStart = lateStart != 0

	var err error
	if t.CreatedAt, err = parseTime(createdAt); err != nil {
		return Task{}, wrapTimeErr("task created_at", err)
	}
	if t.UpdatedAt, err = parseTime(updatedAt); err != nil {
		return Task{}, wrapTimeErr("task updated_at", err)
	}
	for _, opt := range []struct {
		name string
		raw  sql.NullString
		dst  **time.Time
	}{
		{"task ready_at", readyAt, &t.ReadyAt},
		{"task start_claimed_at", startClaimedAt, &t.StartClaimedAt},
		{"task started_at", startedAt, &t.StartedAt},
		{"task finished_at", finishedAt, &t.FinishedAt},
		{"task cleanup_first_failure_at", cleanupFirstFailureAt, &t.CleanupFirstFailureAt},
		{"task cleanup_next_retry_at", cleanupNextRetryAt, &t.CleanupNextRetryAt},
		{"task scheduled_for", scheduledFor, &t.ScheduledFor},
	} {
		v, err := parseOptionalTime(opt.raw)
		if err != nil {
			return Task{}, wrapTimeErr(opt.name, err)
		}
		*opt.dst = v
	}
	t.Arms = []TaskArm{}
	return t, nil
}

// execer is satisfied by both *sql.DB and *sql.Tx, so each domain registers its
// result inside its own terminal-state transaction (TS-10.R7).
type execer interface {
	Exec(query string, args ...any) (sql.Result, error)
}

// RegisterWorkResultTx records one source's normalized terminal outcome,
// callable from whichever transaction commits the domain's terminal state. It
// is unique per source and immutable once written, so a second registration
// for the same source is a conflict rather than an overwrite (TS-10.R8).
func RegisterWorkResultTx(db execer, result WorkResult, now time.Time) error {
	res, err := db.Exec(`
INSERT OR IGNORE INTO work_results(source_kind, source_id, outcome, raw_label, summary, recorded_at)
VALUES(?, ?, ?, ?, ?, ?)`,
		result.SourceKind, result.SourceID, result.Outcome, result.RawLabel, result.Summary,
		formatTime(now))
	if err != nil {
		return fmt.Errorf("state: register work result: %w", err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return fmt.Errorf("state: register work result rows: %w", err)
	}
	if n == 0 {
		return ErrWorkResultRecorded
	}
	return nil
}

// ReadWorkResult returns one source's registered outcome.
func (s *Store) ReadWorkResult(sourceKind, sourceID string) (WorkResult, error) {
	var r WorkResult
	var recordedAt string
	err := s.db.QueryRow(`
SELECT source_kind, source_id, outcome, raw_label, summary, recorded_at
FROM work_results WHERE source_kind = ? AND source_id = ?`, sourceKind, sourceID).
		Scan(&r.SourceKind, &r.SourceID, &r.Outcome, &r.RawLabel, &r.Summary, &recordedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return WorkResult{}, ErrNotFound
	}
	if err != nil {
		return WorkResult{}, fmt.Errorf("state: read work result: %w", err)
	}
	if r.RecordedAt, err = parseTime(recordedAt); err != nil {
		return WorkResult{}, wrapTimeErr("work result recorded_at", err)
	}
	return r, nil
}

func encodeOutcomeSet(outcomes []string) string {
	if len(outcomes) == 0 {
		return ""
	}
	sorted := append([]string{}, outcomes...)
	sort.Strings(sorted)
	return strings.Join(sorted, ",")
}

func decodeOutcomeSet(raw string) []string {
	if raw == "" {
		return nil
	}
	return strings.Split(raw, ",")
}

// EvaluateSource applies one source's registered result to every arm naming it,
// then advances the tasks those arms belong to. Evaluation is event-driven: a
// committed registration re-evaluates only the arms that name that source, never
// the whole graph (TS-10.R3). It reads the durable registration rather than
// taking an outcome from the caller, so it cannot disagree with the record and
// is safe to re-run — which is what the startup sweep does (TS-10.R15).
func (s *Store) EvaluateSource(sourceKind, sourceID string) ([]Task, error) {
	result, err := s.ReadWorkResult(sourceKind, sourceID)
	if errors.Is(err, ErrNotFound) {
		if sourceKind == SourceTask {
			return s.resolveArms(func(tx *sql.Tx, _ time.Time) error {
				parked, err := parkedTaskSource(tx, sourceID)
				if err != nil || !parked {
					return err
				}
				_, err = tx.Exec(`UPDATE task_arms SET state = ?
WHERE kind = ? AND source_kind = ? AND source_id = ? AND state = ?
  AND NOT EXISTS (SELECT 1 FROM work_results WHERE source_kind = ? AND source_id = ?)`,
					ArmUnsatisfiable, ArmWorkResult, SourceTask, sourceID, ArmUnsatisfied,
					SourceTask, sourceID)
				return err
			}, armsNamingSource(sourceKind, sourceID))
		}
		return []Task{}, nil
	}
	if err != nil {
		return nil, err
	}
	return s.resolveArms(func(tx *sql.Tx, now time.Time) error {
		// An arm is satisfied when the registered outcome is in its set and
		// unsatisfiable on any other terminal outcome — the two are decided in the
		// same pass so no arm is left waiting on a result that already arrived
		// (FS-16.R5, R8).
		if _, err := tx.Exec(`
UPDATE task_arms SET state = ?, satisfied_at = ?
WHERE kind = ? AND source_kind = ? AND source_id = ? AND state = ?
  AND instr(',' || satisfying_outcomes || ',', ',' || ? || ',') > 0`,
			ArmSatisfied, formatTime(now), ArmWorkResult, sourceKind, sourceID,
			ArmUnsatisfied, result.Outcome); err != nil {
			return fmt.Errorf("state: satisfy arms: %w", err)
		}
		if _, err := tx.Exec(`
UPDATE task_arms SET state = ?
WHERE kind = ? AND source_kind = ? AND source_id = ? AND state = ?`,
			ArmUnsatisfiable, ArmWorkResult, sourceKind, sourceID, ArmUnsatisfied); err != nil {
			return fmt.Errorf("state: park arms: %w", err)
		}
		return nil
	}, armsNamingSource(sourceKind, sourceID))
}

func parkedTaskSource(tx *sql.Tx, taskID string) (bool, error) {
	var parked bool
	err := tx.QueryRow(`SELECT EXISTS(SELECT 1 FROM tasks WHERE task_id = ? AND state = ?)`,
		taskID, TaskDependencyFailed).Scan(&parked)
	return parked, err
}

// ParkedTaskSourcesAfter lists parked prerequisites with unresolved dependents.
func (s *Store) ParkedTaskSourcesAfter(after string, limit int) ([]string, error) {
	rows, err := s.db.Query(`SELECT t.task_id FROM tasks t
WHERE t.task_id > ? AND t.state = 'dependency_failed'
  AND EXISTS (SELECT 1 FROM task_arms a WHERE a.kind = 'work_result'
    AND a.source_kind = 'task' AND a.source_id = t.task_id AND a.state = 'unsatisfied')
  AND NOT EXISTS (SELECT 1 FROM work_results w WHERE w.source_kind = 'task' AND w.source_id = t.task_id)
ORDER BY t.task_id LIMIT ?`, after, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

// FireSignal satisfies every signal arm in a project waiting on that name at this
// moment. A signal is not a stored object: firing a name no arm is waiting on
// succeeds and changes nothing, and an arm may name a signal never fired
// (FS-16.R9).
func (s *Store) FireSignal(project, name string) ([]Task, error) {
	owners := `
SELECT DISTINCT a.task_id FROM task_arms a JOIN tasks t ON t.task_id = a.task_id
WHERE a.kind = ? AND a.signal_name = ? AND t.project = ?`
	return s.resolveArms(func(tx *sql.Tx, now time.Time) error {
		if _, err := tx.Exec(`
UPDATE task_arms SET state = ?, satisfied_at = ?
WHERE kind = ? AND signal_name = ? AND state = ?
  AND task_id IN (SELECT task_id FROM tasks WHERE project = ?)`,
			ArmSatisfied, formatTime(now), ArmSignal, name, ArmUnsatisfied, project); err != nil {
			return fmt.Errorf("state: fire signal: %w", err)
		}
		return nil
	}, ownerQuery{sql: owners, args: []any{ArmSignal, name, project}})
}

type ownerQuery struct {
	sql  string
	args []any
}

func armsNamingSource(sourceKind, sourceID string) ownerQuery {
	return ownerQuery{
		sql: `SELECT DISTINCT task_id FROM task_arms
WHERE kind = ? AND source_kind = ? AND source_id = ?`,
		args: []any{ArmWorkResult, sourceKind, sourceID},
	}
}

// resolveArms runs one arm transition and the task advance it implies in a single
// transaction, so a task can never be observed with every arm satisfied while
// still armed. It returns the tasks whose state actually changed.
func (s *Store) resolveArms(transition func(*sql.Tx, time.Time) error, owners ownerQuery) ([]Task, error) {
	tx, err := s.db.Begin()
	if err != nil {
		return nil, fmt.Errorf("state: begin arm evaluation: %w", err)
	}
	defer tx.Rollback()

	taskIDs, err := queryTaskIDs(tx, owners)
	if err != nil {
		return nil, err
	}
	now := timeNow()
	if err := transition(tx, now); err != nil {
		return nil, err
	}
	changed, err := advanceArmedTasks(tx, taskIDs, now)
	if err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, fmt.Errorf("state: commit arm evaluation: %w", err)
	}

	tasks := []Task{}
	for _, id := range changed {
		task, err := s.ReadTask(id)
		if err != nil {
			return nil, err
		}
		tasks = append(tasks, task)
	}
	return tasks, nil
}

func queryTaskIDs(tx *sql.Tx, owners ownerQuery) ([]string, error) {
	rows, err := tx.Query(owners.sql, owners.args...)
	if err != nil {
		return nil, fmt.Errorf("state: list arm owners: %w", err)
	}
	defer rows.Close()
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, fmt.Errorf("state: scan arm owner: %w", err)
		}
		ids = append(ids, id)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("state: iterate arm owners: %w", err)
	}
	return ids, nil
}

// advanceArmedTasks applies both promotions as single conditional statements, so
// availability and the transition are decided together and two evaluators racing
// on one task cannot both advance it (TS-10.R4, INV §5). Parking wins over
// readiness: an unsatisfiable arm can never be repaired in place, so a task
// carrying one is never ready however many others are satisfied (FS-16.R8).
func advanceArmedTasks(tx *sql.Tx, taskIDs []string, now time.Time) ([]string, error) {
	stamp := formatTime(now)
	var changed []string
	for _, id := range taskIDs {
		res, err := tx.Exec(`
UPDATE tasks SET `+taskParkColumns+`, revision = revision + 1, updated_at = ?
WHERE task_id = ? AND state IN (?, ?)
  AND EXISTS (SELECT 1 FROM task_arms WHERE task_id = tasks.task_id AND state = ?)`,
			parkedAttentionReason, stamp,
			id, TaskArmed, TaskReady, ArmUnsatisfiable)
		if err != nil {
			return nil, fmt.Errorf("state: park task: %w", err)
		}
		parked, err := res.RowsAffected()
		if err != nil {
			return nil, fmt.Errorf("state: park task rows: %w", err)
		}
		if parked > 0 {
			changed = append(changed, id)
			continue
		}
		res, err = tx.Exec(`
UPDATE tasks SET state = ?, ready_at = ?, revision = revision + 1, updated_at = ?
WHERE task_id = ? AND state = ?
  AND NOT EXISTS (SELECT 1 FROM task_arms WHERE task_id = tasks.task_id AND state != ?)`,
			TaskReady, stamp, stamp, id, TaskArmed, ArmSatisfied)
		if err != nil {
			return nil, fmt.Errorf("state: ready task: %w", err)
		}
		ready, err := res.RowsAffected()
		if err != nil {
			return nil, fmt.Errorf("state: ready task rows: %w", err)
		}
		if ready > 0 {
			changed = append(changed, id)
		}
	}
	return changed, nil
}

// MaxTaskStartAttempts bounds how many times a task's start may genuinely fail
// before it parks. A deferral is not a failure and spends none of them
// (FS-16.R25).
const MaxTaskStartAttempts = 3

// TaskReservation is what a start attempt records durably before any launch,
// resume, or prompt happens. It identifies the attempt for recovery and holds
// the exclusive assignment claim; it authorizes nothing on its own, and only
// confirmation turns it into the assignee membership that authorizes attached
// context reads (TS-10.R4, FS-16 §3).
type TaskReservation struct {
	AttemptID  string
	AgentID    string
	Generation string
	// Claim is created, woke, or borrowed: whether this start will bring the
	// runtime up, wake a stopped one, or use one that is already up for someone
	// else's reasons. Only the first two consume a budget slot and only the first
	// two are stopped when the task finishes (FS-16.R4, R7).
	Claim string
}

// ReadyTasks lists tasks waiting for admission in the order they became ready,
// at most limit of them. The limit is the caller's: whatever one dispatch pass
// leaves is still ready for the next one.
func (s *Store) ReadyTasks(limit int) ([]Task, error) {
	page, err := s.ReadyTasksAfter(limit, ReadyTaskCursor{})
	if err != nil {
		return nil, err
	}
	tasks := make([]Task, 0, len(page))
	for _, row := range page {
		if row.Err != nil {
			return nil, row.Err
		}
		tasks = append(tasks, row.Task)
	}
	return tasks, nil
}

// ReadyTaskCursor is a position in the durable admission order. Its zero value
// starts a sweep from the beginning. The key stays as stored, so a row whose
// ordinal is itself unreadable still has a place.
type ReadyTaskCursor struct{ order any }

// ReadyTaskRow is one visited row of a ready page. Err reports a row that could
// not be decoded; its cursor is still valid.
type ReadyTaskRow struct {
	Task   Task
	Cursor ReadyTaskCursor
	Err    error
}

// ReadyTasksAfter uses the cursor's persisted readiness ordinal. It remains
// valid even when the cursor's row leaves the ready queue. One unreadable row is
// reported in place and never hides the rows after it (TS-01.R49, INV §7).
func (s *Store) ReadyTasksAfter(limit int, after ReadyTaskCursor) ([]ReadyTaskRow, error) {
	if after.order == nil {
		after.order = int64(0)
	}
	rows, err := s.db.Query(taskSelect+` WHERE state = ? AND ready_order > ? ORDER BY ready_order LIMIT ?`,
		TaskReady, after.order, limit)
	if err != nil {
		return nil, fmt.Errorf("state: list ready tasks: %w", err)
	}
	defer rows.Close()
	page := []ReadyTaskRow{}
	for rows.Next() {
		var row ReadyTaskRow
		var taskID sql.NullString // SQLite lets a TEXT primary key hold NULL
		if err := scanColumns(rows, map[string]any{"task_id": &taskID, "ready_order": &row.Cursor.order}); err != nil {
			return nil, fmt.Errorf("state: read ready task order: %w", err)
		}
		if row.Task, row.Err = scanTask(rows); row.Err != nil {
			row.Err = fmt.Errorf("state: ready task %q: %w", taskID.String, row.Err)
		}
		page = append(page, row)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("state: iterate ready tasks: %w", err)
	}
	return page, nil
}

// AdmitReadyTask moves one ready task to starting, taking capacity and the
// exclusive assignment claim in the same statement that records the reservation
// (TS-10.R4, R17, R18, INV §5). Deciding availability and claiming separately
// would let two dispatch passes each see a free slot, or two tasks each see the
// same agent unassigned, and both commit.
//
// It reports false with no error when the task was not admitted: it is no longer
// ready, the budget is full, or another task already holds its target agent.
// None of those is a failed start attempt — the task is still ready
// with its allowance and its place in the admission order intact (FS-16.R25) —
// so they are not errors. The capacityFull result identifies budget exhaustion
// for a runtime-consuming claim. Read that fact in the same transaction as
// the claim so a racing release cannot let younger work jump the queue.
func (s *Store) AdmitReadyTask(taskID string, reservation TaskReservation, budget int) (task Task, admitted, capacityFull bool, err error) {
	tx, err := s.db.Begin()
	if err != nil {
		return Task{}, false, false, err
	}
	defer tx.Rollback()
	now := timeNow()
	stamp := formatTime(now)
	res, err := tx.Exec(`
UPDATE tasks
SET state = ?, assigned_agent_id = ?, assigned_generation = ?, runtime_claim = ?,
  start_attempt_id = ?, start_claimed_at = ?, revision = revision + 1, updated_at = ?
WHERE task_id = ? AND state = ?
  AND `+noRunningRoomAttempt+`
  -- The scan may be past a busy target when it becomes idle. Its oldest
  -- ready task still owns first refusal, even across a page boundary.
  -- A pending continuation already has exclusive membership.
  AND (tasks.continuation_pending = 1 OR NOT EXISTS (SELECT 1 FROM tasks AS older WHERE older.state='ready'
      AND COALESCE(NULLIF(older.assigned_agent_id,''),older.target_agent_id)=?
      AND older.ready_order < tasks.ready_order`+olderTaskRunOpenClause+`))
  AND (? = ? OR `+taskCapacityFreeClause+`)`+taskRunOpenClause,
		TaskStarting, reservation.AgentID, reservation.Generation, reservation.Claim,
		reservation.AttemptID, stamp, stamp,
		taskID, TaskReady, reservation.AgentID, reservation.AgentID,
		reservation.Claim, ClaimBorrowed,
		ClaimCreated, ClaimWoke, budget)
	if isUniqueViolation(err) {
		// The partial unique index over an active assignee refused the claim:
		// another task is already starting or running on this agent (TS-10.R18).
		// The loser stays ready and nothing was written.
		return Task{}, false, false, nil
	}
	if err != nil {
		return Task{}, false, false, fmt.Errorf("state: admit ready task: %w", err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return Task{}, false, false, fmt.Errorf("state: admit ready task rows: %w", err)
	}
	if n == 0 {
		if reservation.Claim == ClaimBorrowed {
			return Task{}, false, false, nil
		}
		free, err := taskRuntimeCapacityFree(tx, budget)
		return Task{}, false, !free && err == nil, err
	}
	if err := tx.Commit(); err != nil {
		return Task{}, false, false, fmt.Errorf("state: commit ready task admission: %w", err)
	}
	task, err = s.ReadTask(taskID)
	return task, err == nil, false, err
}

// ConfirmTaskStart promotes a reservation into durable assignee membership once
// the assignment has crossed into a live runtime: only then is the task running
// (TS-10.R4, FS-16.R6). The attempt id is required, so a start abandoned and
// re-admitted cannot be confirmed by its predecessor's late success.
func (s *Store) ConfirmTaskStart(taskID, attemptID string) (Task, bool, error) {
	return s.ConfirmTaskExecution(taskID, attemptID, "", "")
}

// ConfirmTaskExecution is the one transition into running for an admitted task
// turn: in a single update it binds the live runtime generation and the claimed
// turn and copies the reserved attempt id into the execution handle, before the
// provider can call any tool (TS-10.R64). An empty generation or turn keeps the
// recorded value. It confirms a staged assignment, not provider receipt.
func (s *Store) ConfirmTaskExecution(taskID, attemptID, generation, turnID string) (Task, bool, error) {
	tx, err := s.db.Begin()
	if err != nil {
		return Task{}, false, fmt.Errorf("state: begin confirm task start: %w", err)
	}
	defer tx.Rollback()
	now := formatTime(timeNow())
	res, err := tx.Exec(`
UPDATE tasks SET state = ?, started_at = ?, execution_handle = ?,
  assigned_generation = CASE WHEN ? = '' THEN assigned_generation ELSE ? END,
  execution_turn = CASE WHEN ? = '' THEN execution_turn ELSE ? END,
  continuation_pending = 0, resume_needed = 0, revision = revision + 1, updated_at = ?
WHERE task_id = ? AND state = ? AND start_attempt_id = ?`,
		TaskRunning, now, attemptID, generation, generation, turnID, turnID, now, taskID, TaskStarting, attemptID)
	if err != nil {
		return Task{}, false, fmt.Errorf("state: confirm task start: %w", err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return Task{}, false, fmt.Errorf("state: confirm task start rows: %w", err)
	}
	if n == 0 {
		return Task{}, false, nil
	}
	// The task and its applicable standing authority are one admission. A
	// binding failure must leave the reservation retryable and send no prompt.
	var stageCount int
	if err := tx.QueryRow(`SELECT COUNT(*) FROM pipeline_stage_tasks WHERE task_id = ?`, taskID).Scan(&stageCount); err != nil {
		return Task{}, false, err
	}
	if stageCount != 0 {
		var agentID, boundGeneration string
		if err := tx.QueryRow(`SELECT assigned_agent_id, COALESCE(assigned_generation, '') FROM tasks WHERE task_id = ?`, taskID).Scan(&agentID, &boundGeneration); err != nil {
			return Task{}, false, err
		}
		if err := bindPipelineStageTaskStandingAgentTx(tx, taskID, agentID, &boundGeneration); err != nil {
			return Task{}, false, err
		}
	}
	// A charged pipeline recovery ends once its owner executes again; a later
	// failure is a new recovery operation (TS-09.R70).
	if _, err := tx.Exec(`UPDATE pipeline_runs SET recovery_effect_key = '' WHERE recovery_effect_key = ?`, taskID); err != nil {
		return Task{}, false, fmt.Errorf("state: settle pipeline recovery effect: %w", err)
	}
	// The saved wait set stays as this execution's continuation context: the
	// resumed turn carries it inline and get_assigned_task refreshes it. A
	// running task without a pending yield is never woken by it, and the next
	// wait, terminal result or deletion replaces it (TS-10.R29/R33/R53).
	if err := tx.Commit(); err != nil {
		return Task{}, false, fmt.Errorf("state: commit confirm task start: %w", err)
	}
	task, err := s.ReadTask(taskID)
	return task, err == nil, err
}

// SetTaskStartGeneration replaces a stopped agent's provisional attempt id
// with the generation its resume actually registered before confirmation.
func (s *Store) SetTaskStartGeneration(taskID, attemptID, generation string) (Task, bool, error) {
	if generation == "" {
		return Task{}, false, nil
	}
	return s.settleTaskStart(taskID, attemptID, `
UPDATE tasks SET assigned_generation = ?, revision = revision + 1, updated_at = ?
WHERE task_id = ? AND state = ? AND start_attempt_id = ?`,
		[]any{generation}, "set task start generation")
}

// keepConfirmedAssignee clears only a start's reservation. An assignee an
// earlier start already confirmed is durable membership, so a deferred or failed
// retry or continuation resumes that same agent instead of minting another
// (FS-16.R23, TS-10.R4/R48).
const keepConfirmedAssignee = `assigned_agent_id = CASE WHEN started_at IS NULL THEN NULL ELSE assigned_agent_id END`

const taskCommitmentClause = `(state IN ('starting','running','waiting') OR (state = 'ready' AND continuation_pending = 1))`
const activeTaskAssignmentClause = taskCommitmentClause + ` AND state <> 'ready'`

const clearTaskContinuation = `pending_yield = 0, continuation_pending = 0, resume_needed = 0`
const taskParkColumns = `state = 'dependency_failed', attention_reason = ?, ` + clearTaskContinuation

// taskParkColumnsWhen is taskParkColumns applied only when cond holds; otherwise
// the row moves to otherwise and keeps its other columns. It takes the same one
// argument, the attention reason (TS-01.R50).
func taskParkColumnsWhen(cond, otherwise string) string {
	keep := func(column, parked string) string {
		return column + ` = CASE WHEN ` + cond + ` THEN ` + parked + ` ELSE ` + column + ` END`
	}
	return `state = CASE WHEN ` + cond + ` THEN 'dependency_failed' ELSE '` + otherwise + `' END, ` +
		keep("attention_reason", "?") + `, ` + keep("pending_yield", "0") + `, ` +
		keep("continuation_pending", "0") + `, ` + keep("resume_needed", "0")
}

const releaseTaskStartColumns = keepConfirmedAssignee + `, assigned_generation = '',
runtime_claim = '', start_attempt_id = '', start_claimed_at = NULL`

func finishTaskRow(tx *sql.Tx, taskID, from, source string, result TaskResult, release bool, stamp string) (sql.Result, error) {
	return tx.Exec(`UPDATE tasks SET state = ?, outcome = ?, outcome_source = ?, outcome_summary = ?,
outcome_details = ?, attention_reason = '', pending_release = ?, `+clearTaskContinuation+`,
cleanup_phase = '', cleanup_effect_key = '', cleanup_failure_count = 0,
cleanup_first_failure_at = NULL, cleanup_next_retry_at = NULL, cleanup_last_error = '',
cleanup_unsafe = 0, finished_at = ?, revision = revision + 1, updated_at = ?
WHERE task_id = ? AND state = ?`,
		TaskFinished, result.Outcome, source, result.Summary, result.Details, release, stamp, stamp, taskID, from)
}

// AbandonTaskStart returns a task whose start produced no confirmed runtime to
// ready, releasing its assignment claim and its slot and spending no attempt.
// This is the deferral path — a lost lifecycle claim, a start the caller gave up
// before any effect, or a recovery sweep resolving a reservation it reaped
// (FS-16.R25, TS-10.R15).
func (s *Store) AbandonTaskStart(taskID, attemptID string) (Task, bool, error) {
	return s.settleTaskStart(taskID, attemptID, `
UPDATE tasks SET state = ?, `+releaseTaskStartColumns+`,
  revision = revision + 1, updated_at = ?
WHERE task_id = ? AND state = ? AND start_attempt_id = ?`,
		[]any{TaskReady}, "abandon task start")
}

// FailTaskStart spends one attempt on a start that genuinely failed — a launch
// that did not start, a resume that did not complete, or a target that became
// ineligible — and returns the task to ready. When the last attempt is spent the
// task parks as dependency_failed recording that failure, so a start can never
// retry forever and never fails silently (FS-16.R8, R25, INV §8).
func (s *Store) FailTaskStart(taskID, attemptID, reason string) (Task, bool, error) {
	return s.settleTaskStart(taskID, attemptID, `
UPDATE tasks SET
  `+taskParkColumnsWhen(fmt.Sprintf("start_attempt_count + 1 >= %d", MaxTaskStartAttempts), TaskReady)+`,
  start_attempt_count = start_attempt_count + 1,
  `+releaseTaskStartColumns+`,
  revision = revision + 1, updated_at = ?
WHERE task_id = ? AND state = ? AND start_attempt_id = ?`,
		[]any{reason}, "fail task start")
}

// ParkTaskStart parks a task whose target can never become eligible — a deleted,
// archived, or terminal-interface agent. Retrying that is not a repair, so it
// spends no attempt and goes straight to dependency_failed with the reason
// (FS-16.R8, R19).
func (s *Store) ParkTaskStart(taskID, attemptID, reason string) (Task, bool, error) {
	return s.settleTaskStart(taskID, attemptID, `
UPDATE tasks SET `+taskParkColumns+`, `+releaseTaskStartColumns+`,
  revision = revision + 1, updated_at = ?
WHERE task_id = ? AND state = ? AND start_attempt_id = ?`,
		[]any{reason}, "park task start")
}

// settleTaskStart runs one conditional statement that resolves a starting row,
// guarded by the attempt id that reserved it. A statement that matches nothing
// means the attempt is no longer the task's current one, which is an outcome
// rather than an error: a late worker must never overwrite a newer transition.
func (s *Store) settleTaskStart(taskID, attemptID, stmt string, leading []any, what string) (Task, bool, error) {
	args := append(append([]any{}, leading...), formatTime(timeNow()), taskID, TaskStarting, attemptID)
	res, err := s.db.Exec(stmt, args...)
	if err != nil {
		return Task{}, false, fmt.Errorf("state: %s: %w", what, err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return Task{}, false, fmt.Errorf("state: %s rows: %w", what, err)
	}
	if n == 0 {
		return Task{}, false, nil
	}
	task, err := s.ReadTask(taskID)
	return task, err == nil, err
}

// AssignedTask returns the one task this agent owns — starting, running, or
// waiting — or ErrNotFound. The partial unique index guarantees there is at most
// one, so this needs no ordering or tie-break (FS-16.R2, TS-10.R18).
func (s *Store) AssignedTask(agentID string) (Task, error) {
	task, err := scanTask(s.db.QueryRow(taskSelect+`
WHERE assigned_agent_id = ? AND `+activeTaskAssignmentClause, agentID))
	if errors.Is(err, sql.ErrNoRows) {
		return Task{}, ErrNotFound
	}
	if err != nil {
		return Task{}, err
	}
	arms, err := s.readTaskArms(task.TaskID)
	if err != nil {
		return Task{}, err
	}
	task.Arms = arms
	return task, nil
}

// TaskAssignment returns the active assignment, including a continuation that
// is ready or starting but has not yet reacquired runtime ownership.
func (s *Store) TaskAssignment(agentID string) (Task, error) {
	task, err := scanTask(s.db.QueryRow(taskSelect+`
WHERE assigned_agent_id = ? AND `+taskCommitmentClause, agentID))
	if errors.Is(err, sql.ErrNoRows) {
		return Task{}, ErrNotFound
	}
	if err != nil {
		return Task{}, err
	}
	task.Arms, err = s.readTaskArms(task.TaskID)
	return task, err
}

// ListTaskAttachments returns a task's context attachments, oldest first. The
// attachment holds only the canonical reference id and its own presentation: it
// authorizes nothing and copies no content (FS-16.R10, TS-10.R12).
func (s *Store) ListTaskAttachments(taskID string) ([]TaskAttachment, error) {
	rows, err := s.db.Query(`
SELECT task_id, context_ref_id, label, description, created_at
FROM task_attachments WHERE task_id = ? ORDER BY created_at, context_ref_id`, taskID)
	if err != nil {
		return nil, fmt.Errorf("state: list task attachments: %w", err)
	}
	defer rows.Close()
	out := []TaskAttachment{}
	for rows.Next() {
		var a TaskAttachment
		var createdAt string
		if err := rows.Scan(&a.TaskID, &a.ContextRefID, &a.Label, &a.Description, &createdAt); err != nil {
			return nil, fmt.Errorf("state: scan task attachment: %w", err)
		}
		if a.CreatedAt, err = parseTime(createdAt); err != nil {
			return nil, wrapTimeErr("task attachment created_at", err)
		}
		out = append(out, a)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("state: iterate task attachments: %w", err)
	}
	return out, nil
}

// ErrTaskNotAssigned is returned when the caller does not hold the assignment it
// is reporting on — a different agent, or the same agent's earlier generation.
var ErrTaskNotAssigned = errors.New("state: caller does not hold this assignment")

// ErrTaskNotReportable is returned when a task is in no state to take a result.
var ErrTaskNotReportable = errors.New("state: task cannot take a result in this state")

// TaskResult is one recorded outcome for a task.
type TaskResult struct {
	Outcome string
	Summary string
	Details string
	// Outputs are immutable named values accepted with this result. They are
	// intentionally task-owned: pipeline stages consume the same result record
	// as ordinary dependent work rather than maintaining a second report store.
	Outputs map[string]string
	// Decision is the run owner's optional pipeline decision. Only a stage
	// result may carry it; it is recorded with the stage, not the task
	// (TS-09.R66).
	Decision *PipelineDecision
}

// TaskLineage is server-derived provenance retained independently of erasable
// task detail. Empty fields mean ordinary, non-pipeline work.
type TaskLineage struct {
	TaskID            string    `json:"task_id"`
	ParentTaskID      string    `json:"parent_task_id,omitempty"`
	PipelineRunID     string    `json:"pipeline_run_id,omitempty"`
	PipelineStageID   string    `json:"pipeline_stage_id,omitempty"`
	CreationAttemptID string    `json:"creation_attempt_id,omitempty"`
	CreatedAt         time.Time `json:"created_at"`
}

// PipelineStageTask is the authoritative association between one ordered stage
// attempt and its standing-owner task. It is not inferred from an agent id.
type PipelineStageTask struct {
	RunID             string     `json:"run_id"`
	StageIndex        int        `json:"stage_index"`
	AttemptNumber     int        `json:"attempt_number"`
	StageID           string     `json:"stage_id"`
	TaskID            string     `json:"task_id"`
	StandingAgentID   string     `json:"standing_agent_id,omitempty"`
	CoordinatorTaskID string     `json:"coordinator_task_id,omitempty"`
	AssignmentDigest  string     `json:"assignment_digest,omitempty"`
	State             string     `json:"state"`
	ClosureRevision   int64      `json:"closure_revision"`
	CreatedAt         time.Time  `json:"created_at"`
	ClosedAt          *time.Time `json:"closed_at,omitempty"`
	// ExecutionKind is "agent" for a standing-owner stage task or "think_tank"
	// for a room-backed stage bound to RoomID (TS-09.R52).
	ExecutionKind string `json:"execution_kind"`
	RoomID        string `json:"room_id,omitempty"`
	// SourceEntrySeq is the accepted synthesis entry (TS-09.R53).
	SourceEntrySeq int64 `json:"source_entry_seq,omitempty"`
	// AcceptanceEntrySeq and AcceptanceAttempts retain an unpublished synthesis
	// acceptance obligation and its bounded automatic recovery progress.
	AcceptanceEntrySeq int64 `json:"acceptance_entry_seq,omitempty"`
	AcceptanceAttempts int   `json:"acceptance_attempts,omitempty"`
	// VisitSequence is this visit's place in the run's chronology; the run
	// cursor is the highest one, independent of template order (TS-09.R67).
	VisitSequence int `json:"visit_sequence"`
	// DecisionSourceTaskID marks a decision-only owner visit that decides
	// what follows that accepted room result; it cannot itself satisfy a
	// required check (TS-09.R66).
	DecisionSourceTaskID string `json:"decision_source_task_id,omitempty"`
	// InputRefs freezes this activation's selected inputs and the accepted
	// result each came from; later producers do not rewrite it (TS-09.R67).
	InputRefs []PipelineInputRef `json:"input_refs"`
}

// PipelineInputRef is one frozen input of a stage activation: the named value
// it read and that value's source when the visit was created.
type PipelineInputRef struct {
	Name         string `json:"name"`
	Value        string `json:"value"`
	SourceKind   string `json:"source_kind,omitempty"`
	SourceTaskID string `json:"source_task_id,omitempty"`
	SourceRoomID string `json:"source_room_id,omitempty"`
}

const (
	StageExecutionAgent     = "agent"
	StageExecutionThinkTank = "think_tank"
)

// RecordAgentTaskResult commits the assignee's result and a durable intent to
// release its runtime in one transaction, and registers the outcome in the
// shared result layer in the same commit (TS-10.R7, R19, FS-16.R3).
//
// The stop is deliberately not part of it: stopping a process cannot be
// transactional, and the reporting agent is still waiting on this call's own
// response. The claim and the budget slot stay held until the reporting turn
// ends, and because the intent is durable a crash in between cannot strand a
// live task-owned runtime (INV §15).
// RecordAgentTaskResult accepts an ordinary (non-stage) result. An execution
// handle is optional here so a client that reports without one still works, but
// a handle that is supplied must match this execution: a stale handle names an
// assignment that has already ended and must not land on the current one
// (TS-10.R28/R31).
func (s *Store) RecordAgentTaskResult(taskID, agentID, generation, executionHandle string, result TaskResult) (Task, error) {
	return s.recordAgentTaskResult(taskID, agentID, generation, executionHandle, "", result)
}

// TaskForAgentExecution resolves a supplied attempt under an authenticated
// registration. Acceptance independently checks the binding in its transaction.
func (s *Store) TaskForAgentExecution(agentID, generation, handle string) (Task, error) {
	if generation == "" || handle == "" || len(handle) > 128 {
		return Task{}, ErrTaskNotAssigned
	}
	task, err := scanTask(s.db.QueryRow(taskSelect+`
WHERE assigned_agent_id = ? AND assigned_generation = ? AND execution_handle = ? AND state = ?`,
		agentID, generation, handle, TaskRunning))
	if errors.Is(err, sql.ErrNoRows) {
		return Task{}, ErrTaskNotAssigned
	}
	return task, err
}

func (s *Store) RecordBoundAgentTaskResult(taskID, agentID, generation, handle, turn string, result TaskResult) (Task, error) {
	if generation == "" || handle == "" || turn == "" {
		return Task{}, ErrTaskNotAssigned
	}
	return s.recordAgentTaskResult(taskID, agentID, generation, handle, turn, result)
}

func (s *Store) recordAgentTaskResult(taskID, agentID, generation, executionHandle, executionTurn string, result TaskResult) (Task, error) {
	if err := ValidateAgentTaskResult(result); err != nil {
		return Task{}, err
	}
	tx, err := s.db.Begin()
	if err != nil {
		return Task{}, fmt.Errorf("state: begin record task result: %w", err)
	}
	defer tx.Rollback()

	var taskState, assignedAgent, assignedGeneration, storedHandle, storedTurn string
	var pendingYield, pendingRelease int
	err = tx.QueryRow(`
SELECT state, COALESCE(assigned_agent_id, ''), assigned_generation, execution_handle, execution_turn, pending_yield, pending_release
FROM tasks WHERE task_id = ?`, taskID).Scan(&taskState, &assignedAgent, &assignedGeneration, &storedHandle, &storedTurn, &pendingYield, &pendingRelease)
	if errors.Is(err, sql.ErrNoRows) {
		return Task{}, ErrNotFound
	}
	if err != nil {
		return Task{}, fmt.Errorf("state: read task for result: %w", err)
	}
	if !OwnsReportedWork(agentID, generation, assignedAgent, assignedGeneration) {
		return Task{}, ErrTaskNotAssigned
	}
	if executionHandle != "" && executionHandle != storedHandle {
		return Task{}, ErrTaskNotAssigned
	}
	if executionTurn != "" {
		if storedTurn != executionTurn || taskState != TaskRunning || pendingRelease != 0 {
			return Task{}, ErrTaskNotAssigned
		}
		closed, err := taskRunClosed(tx, taskID)
		if err != nil {
			return Task{}, err
		}
		if closed {
			return Task{}, ErrTaskNotReportable
		}
	}
	// A result is accepted from the assignment's own states only. A finished task
	// is immutable, and an interrupted one has no live assignee to report it
	// (FS-16.R3, R22).
	if pendingYield != 0 || (taskState != TaskStarting && taskState != TaskRunning) {
		return Task{}, ErrTaskNotReportable
	}
	now := timeNow()
	stamp := formatTime(now)
	if _, err := finishTaskRow(tx, taskID, taskState, "agent", result, true, stamp); err != nil {
		return Task{}, fmt.Errorf("state: record task result: %w", err)
	}
	if err := RegisterWorkResultTx(tx, WorkResult{
		SourceKind: SourceTask, SourceID: taskID, Outcome: result.Outcome,
		Summary: result.Summary,
	}, now); err != nil {
		return Task{}, err
	}
	if err := insertTaskResultOutputs(tx, taskID, result.Outputs); err != nil {
		return Task{}, err
	}
	if err := tx.Commit(); err != nil {
		return Task{}, fmt.Errorf("state: commit task result: %w", err)
	}
	return s.ReadTask(taskID)
}

// PendingReleaseTask returns the task whose release this agent's generation owes,
// or ErrNotFound. The generation matters: a resumed agent is a new runtime, and
// the release belonged to the one that reported (TS-10.R19).
func (s *Store) PendingReleaseTask(agentID, generation string) (Task, error) {
	task, err := scanTask(s.db.QueryRow(taskSelect+`
WHERE assigned_agent_id = ? AND assigned_generation = ? AND pending_release = 1`,
		agentID, generation))
	if errors.Is(err, sql.ErrNoRows) {
		return Task{}, ErrNotFound
	}
	if err != nil {
		return Task{}, err
	}
	return task, nil
}

// CompleteTaskRelease clears the runtime claim and the release intent once the
// stop has actually happened or the runtime has been reaped. Until it does, the
// intent stands and recovery finishes it, so no terminal state ever discards
// ownership of a live runtime (TS-10.R19, INV §15).
func (s *Store) CompleteTaskRelease(taskID string) error {
	if _, err := s.db.Exec(`
UPDATE tasks SET pending_release = 0, runtime_claim = '', execution_turn = '', cleanup_phase = '', cleanup_effect_key = '',
  cleanup_failure_count = 0, cleanup_first_failure_at = NULL, cleanup_next_retry_at = NULL,
  cleanup_last_error = '', cleanup_unsafe = 0, attention_reason = CASE WHEN cleanup_phase <> '' THEN '' ELSE attention_reason END,
  revision = revision + 1,
  updated_at = ?
WHERE task_id = ? AND pending_release = 1`, formatTime(timeNow()), taskID); err != nil {
		return fmt.Errorf("state: complete task release: %w", err)
	}
	return nil
}

const (
	cleanupPhaseRelease = "release"
	cleanupPhaseYield   = "yield"
	cleanupAttention    = "cleanup needs attention: "
)

// RecordTaskCleanupFailureClassified retains an unresolved external cleanup
// effect. It changes neither the task outcome nor its execution attempt count
// (TS-10.R35). A transient effect keeps bounded exponential backoff; an unsafe
// one is recorded without an automatic retry, and a caller must explicitly
// repair it after revalidating the process/permission boundary.
func (s *Store) RecordTaskCleanupFailureClassified(taskID, phase, effectKey string, cause error, unsafe bool) (Task, error) {
	if phase != cleanupPhaseRelease && phase != cleanupPhaseYield || effectKey == "" {
		return Task{}, fmt.Errorf("state: invalid task cleanup effect")
	}
	tx, err := s.db.Begin()
	if err != nil {
		return Task{}, fmt.Errorf("state: begin task cleanup failure: %w", err)
	}
	defer tx.Rollback()
	var failures int
	var active bool
	err = tx.QueryRow(`SELECT cleanup_failure_count, CASE WHEN pending_release = 1 OR pending_yield = 1 THEN 1 ELSE 0 END FROM tasks WHERE task_id = ?`, taskID).Scan(&failures, &active)
	if errors.Is(err, sql.ErrNoRows) {
		return Task{}, ErrNotFound
	}
	if err != nil {
		return Task{}, fmt.Errorf("state: read task cleanup effect: %w", err)
	}
	if !active {
		return Task{}, ErrTaskConflict
	}
	failures++
	delay := 2 * time.Second
	for i := 1; i < failures && delay < time.Minute; i++ {
		delay *= 2
	}
	if delay > time.Minute {
		delay = time.Minute
	}
	now := timeNow()
	message := strings.TrimSpace(cause.Error())
	if len(message) > 500 {
		message = message[:500]
	}
	attention := ""
	if unsafe || failures >= 10 {
		attention = cleanupAttention + message
	}
	nextRetry := any(formatTime(now.Add(delay)))
	if unsafe {
		nextRetry = nil
	}
	if _, err := tx.Exec(`
UPDATE tasks SET cleanup_phase = ?, cleanup_effect_key = ?, cleanup_failure_count = ?,
  cleanup_first_failure_at = COALESCE(cleanup_first_failure_at, ?), cleanup_next_retry_at = ?,
  cleanup_last_error = ?, cleanup_unsafe = ?, attention_reason = CASE WHEN ? <> '' THEN ? ELSE attention_reason END,
  revision = revision + 1, updated_at = ?
WHERE task_id = ?`, phase, effectKey, failures, formatTime(now), nextRetry, message, unsafe,
		attention, attention, formatTime(now), taskID); err != nil {
		return Task{}, fmt.Errorf("state: record task cleanup failure: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return Task{}, fmt.Errorf("state: commit task cleanup failure: %w", err)
	}
	return s.ReadTask(taskID)
}

// RepairTaskCleanup re-arms only an unsafe retained effect. It never alters a
// task result, execution attempt, or assignment (TS-10.R35).
func (s *Store) RepairTaskCleanup(taskID string) (Task, error) {
	res, err := s.db.Exec(`UPDATE tasks SET cleanup_unsafe = 0, cleanup_next_retry_at = ?,
  attention_reason = CASE WHEN cleanup_unsafe = 1 THEN '' ELSE attention_reason END,
  revision = revision + 1, updated_at = ?
WHERE task_id = ? AND cleanup_unsafe = 1 AND (pending_release = 1 OR pending_yield = 1)`,
		formatTime(timeNow()), formatTime(timeNow()), taskID)
	if err != nil {
		return Task{}, fmt.Errorf("state: repair task cleanup: %w", err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return Task{}, fmt.Errorf("state: repair task cleanup rows: %w", err)
	}
	if n == 0 {
		return Task{}, ErrTaskConflict
	}
	return s.ReadTask(taskID)
}

// DeferTaskCleanup moves a retained effect's next due time without counting a
// failure: its runtime is busy with a turn the effect must not interrupt
// (TS-10.R35/R48). Only an unresolved, safe effect is touched.
func (s *Store) DeferTaskCleanup(taskID string, until time.Time) error {
	if _, err := s.db.Exec(`UPDATE tasks SET cleanup_next_retry_at = ?
WHERE task_id = ? AND cleanup_unsafe = 0 AND (pending_release = 1 OR pending_yield = 1)`,
		formatTime(until), taskID); err != nil {
		return fmt.Errorf("state: defer task cleanup: %w", err)
	}
	return nil
}

// TaskCleanupKey names one due cleanup and its place in the stored due order.
// Its zero value starts a sweep from the beginning.
type TaskCleanupKey struct{ due, TaskID string }

// DueTaskCleanup returns a bounded batch of unresolved effects whose durable
// retry deadline has passed. Empty deadlines are newly committed intents. It
// reads only keys: the caller rereads each task before acting, so one
// unreadable row cannot hide the others (TS-01.R49, INV §7).
func (s *Store) DueTaskCleanup(limit int, after TaskCleanupKey) ([]TaskCleanupKey, error) {
	if limit <= 0 || limit > 8 {
		limit = 8
	}
	const due = `COALESCE(cleanup_next_retry_at, finished_at, updated_at)`
	rows, err := s.db.Query(`SELECT `+due+`, task_id FROM tasks
WHERE (pending_release = 1 OR pending_yield = 1)
  AND cleanup_unsafe = 0
  AND (cleanup_next_retry_at IS NULL OR cleanup_next_retry_at <= ?)
  AND (`+due+`, task_id) > (?, ?)
ORDER BY `+due+`, task_id LIMIT ?`, formatTime(timeNow()), after.due, after.TaskID, limit)
	if err != nil {
		return nil, fmt.Errorf("state: list due task cleanup: %w", err)
	}
	defer rows.Close()
	out := []TaskCleanupKey{}
	for rows.Next() {
		var key TaskCleanupKey
		var taskID sql.NullString // SQLite lets a TEXT primary key hold NULL
		if err := rows.Scan(&key.due, &taskID); err != nil {
			return nil, fmt.Errorf("state: scan due task cleanup: %w", err)
		}
		key.TaskID = taskID.String
		out = append(out, key)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("state: iterate due task cleanup: %w", err)
	}
	return out, nil
}

// InterruptTaskForAgent moves the task this agent generation was executing to
// interrupted, releasing its runtime claim and its budget slot. An agent that
// exits, crashes, is stopped, or has its runtime switched without recording an
// outcome leaves work interrupted, never successful and never failed: Chuck
// does not convert a process event into a result (FS-16.R16).
//
// The generation is required, so a resumed agent's exit cannot interrupt work
// assigned to the runtime that replaced it. A task that already recorded a
// result is untouched, which is what makes the stop that follows a report safe.
// A wake that ends before its turn was confirmed is a failed start: the worker
// holding that reservation spends the attempt (FS-16.R25).
//
// The returned task ID reports the commit independently of any later detail
// read, because a retry could not find the interrupted row again.
func (s *Store) InterruptTaskForAgent(agentID, generation, reason, recoveryKind string) (string, bool, error) {
	taskID, err := interruptTaskRow(s.db, reason, recoveryKind, `assigned_agent_id = ? AND assigned_generation = ?
  AND NOT (state = 'starting' AND runtime_claim = 'woke')`, agentID, generation)
	if errors.Is(err, sql.ErrNoRows) {
		return "", false, nil
	}
	if err != nil {
		return "", false, fmt.Errorf("state: interrupt task for agent: %w", err)
	}
	return taskID, true, nil
}

// InterruptTask interrupts one task by id, for a recovery sweep that already
// knows which rows it is resolving (TS-10.R15).
func (s *Store) InterruptTask(taskID, reason string) (Task, bool, error) {
	return s.interrupt(reason, "", `task_id = ?`, taskID)
}

// InterruptPipelineOwner retains why the active run's visit was interrupted
// so recovery can make the same decision when the callback does not finish.
func (s *Store) InterruptPipelineOwner(taskID, generation, reason, recoveryKind string) (Task, bool, error) {
	if generation == "" {
		return s.interrupt(reason, recoveryKind, `task_id = ?`, taskID)
	}
	return s.interrupt(reason, recoveryKind, `task_id = ? AND assigned_generation = ? AND pending_release = 0`+taskRunOpenClause, taskID, generation)
}

// InterruptTaskAtRestart settles only the observed assignment. The quota
// decision and interruption share a transaction so a hold cannot appear
// between the check and claim release. The return value reports the commit
// independently of any later detail read.
func (s *Store) InterruptTaskAtRestart(task Task, reason string) (bool, error) {
	tx, err := s.db.Begin()
	if err != nil {
		return false, err
	}
	defer tx.Rollback()
	// Quota continuation owns only confirmed running assignments.
	if task.State == TaskRunning {
		decision, err := decideTurnAdmission(tx, TurnAdmissionRequest{Check: AdmitTaskRestart, Task: task})
		if err != nil || !decision.Allowed {
			return false, err
		}
	}
	_, err = interruptTaskRow(tx, reason, "restart_interrupted",
		`task_id = ? AND state = ? AND start_attempt_id = ? AND execution_handle = ?
AND COALESCE(assigned_agent_id, '') = ? AND assigned_generation = ? AND runtime_claim = ?
AND pending_release = 0`, task.TaskID, task.State, task.StartAttemptID, task.ExecutionHandle,
		task.AssignedAgentID, task.AssignedGeneration, task.RuntimeClaim)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("state: interrupt task at restart: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return false, fmt.Errorf("state: commit restart interruption: %w", err)
	}
	return true, nil
}

func (s *Store) interrupt(reason, recoveryKind, predicate string, identity ...any) (Task, bool, error) {
	taskID, err := interruptTaskRow(s.db, reason, recoveryKind, predicate, identity...)
	if errors.Is(err, sql.ErrNoRows) {
		return Task{}, false, nil
	}
	if err != nil {
		return Task{}, false, fmt.Errorf("state: interrupt task: %w", err)
	}
	task, err := s.ReadTask(taskID)
	return task, err == nil, err
}

func interruptTaskRow(db rowQuerier, reason, recoveryKind, predicate string, identity ...any) (string, error) {
	args := append([]any{TaskInterrupted, reason, recoveryKind, formatTime(timeNow()), TaskStarting, TaskRunning}, identity...)
	var taskID string
	err := db.QueryRow(`
UPDATE tasks SET state = ?, attention_reason = ?, assigned_generation = '', pending_yield = 0,
  continuation_pending = 0, resume_needed = 0,
  runtime_claim = '', execution_turn = '', start_attempt_id = '', start_claimed_at = NULL,
  pipeline_recovery_kind = ?, revision = revision + 1, updated_at = ?
WHERE pending_yield = 0 AND state IN (?, ?) AND `+predicate+`
RETURNING task_id`, args...).Scan(&taskID)
	return taskID, err
}

// TasksInStates lists every task in one of the given states, oldest first. It is
// the startup sweep's bounded read over unfinished work (TS-10.R15).
func (s *Store) TasksInStates(states ...string) ([]Task, error) {
	if len(states) == 0 {
		return []Task{}, nil
	}
	args := make([]any, 0, len(states))
	for _, st := range states {
		args = append(args, st)
	}
	rows, err := s.db.Query(taskSelect+`
WHERE state IN (`+placeholders(len(states))+`) ORDER BY created_at, task_id`, args...)
	if err != nil {
		return nil, fmt.Errorf("state: list tasks by state: %w", err)
	}
	defer rows.Close()
	tasks := []Task{}
	for rows.Next() {
		task, err := scanTask(rows)
		if err != nil {
			return nil, err
		}
		tasks = append(tasks, task)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("state: iterate tasks by state: %w", err)
	}
	return tasks, nil
}

// TasksAwaitingRelease lists tasks whose recorded result committed a release its
// stop never completed, so recovery can finish exactly what was promised
// (TS-10.R19, FS-16.R17).
func (s *Store) TasksAwaitingRelease() ([]Task, error) {
	rows, err := s.db.Query(taskSelect + ` WHERE pending_release = 1 ORDER BY finished_at, task_id`)
	if err != nil {
		return nil, fmt.Errorf("state: list tasks awaiting release: %w", err)
	}
	defer rows.Close()
	tasks := []Task{}
	for rows.Next() {
		task, err := scanTask(rows)
		if err != nil {
			return nil, err
		}
		tasks = append(tasks, task)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("state: iterate tasks awaiting release: %w", err)
	}
	return tasks, nil
}

func placeholders(n int) string {
	return strings.TrimSuffix(strings.Repeat("?,", n), ",")
}

// AttachTaskContext binds canonical context references to a task. The attachment
// holds only the reference id and this task's own presentation: it copies no
// content, duplicates no reference, and creates no direct grant (FS-16.R10,
// TS-10.R12).
func (s *Store) AttachTaskContext(taskID string, attachments []TaskAttachment) error {
	tx, err := s.db.Begin()
	if err != nil {
		return fmt.Errorf("state: begin attach task context: %w", err)
	}
	defer tx.Rollback()
	now := formatTime(timeNow())
	for _, a := range attachments {
		if _, err := tx.Exec(`
INSERT OR REPLACE INTO task_attachments(task_id, context_ref_id, label, description, created_at)
VALUES(?, ?, ?, ?, ?)`, taskID, a.ContextRefID, a.Label, a.Description, now); err != nil {
			return fmt.Errorf("state: attach task context: %w", err)
		}
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("state: commit attach task context: %w", err)
	}
	return nil
}

// ErrTaskHoldsRuntime is returned when deletion is refused because the task
// still owns a runtime claim or an unfinished release (FS-16.R18, TS-10.R16).
var ErrTaskHoldsRuntime = errors.New("state: task still owns a runtime or an unfinished release")

// ErrRetryRequiresRearm is returned for a retry on a task parked by an arm that
// can never be satisfied. A recorded result is immutable, so retrying the same
// arms would park it again at once: the repair is re-arming (FS-16.R23).
var ErrRetryRequiresRearm = errors.New("state: this task is parked by an unsatisfiable prerequisite; re-arm it instead")

// ErrTaskNotRetryable is returned for a retry on a task whose state has no
// execution to re-attempt.
var ErrTaskNotRetryable = errors.New("state: task cannot be retried in this state")

// ErrTaskNotRearmable is returned for a re-arm on a task whose arms have already
// been passed or are moot (FS-16.R23).
var ErrTaskNotRearmable = errors.New("state: task arms cannot be replaced in this state")

// CancelTask writes the one host-owned outcome. It is accepted in every
// non-terminal state, commits the terminal state together with a durable release
// intent while the claim is still held, and registers `cancelled` so a dependent
// armed on this task is resolved rather than left waiting (FS-16.R3, R8,
// TS-10.R19).
func (s *Store) CancelTask(taskID string) (Task, error) {
	return s.finishTask(taskID, TaskResult{Outcome: OutcomeCancelled, Summary: "cancelled"}, "",
		[]string{TaskArmed, TaskReady, TaskStarting, TaskRunning, TaskWaiting, TaskInterrupted, TaskDependencyFailed})
}

// RecordPersonTaskResult is the only non-cancelling way to resolve work whose
// agent went away. It is the counterpart to the agent's report tool rather than
// an override of it, so it is accepted only where no agent will report: on a
// running or interrupted task (FS-16.R22).
func (s *Store) RecordPersonTaskResult(taskID string, result TaskResult) (Task, error) {
	if err := ValidateAgentTaskResult(result); err != nil {
		return Task{}, err
	}
	return s.finishTask(taskID, result, "person", []string{TaskRunning, TaskInterrupted})
}

// finishTask commits one terminal transition, its release intent, and its result
// registration together. The release intent is set only when the task still owns
// a runtime, so a task that never started leaves nothing to release.
func (s *Store) finishTask(taskID string, result TaskResult, source string, from []string) (Task, error) {
	tx, err := s.db.Begin()
	if err != nil {
		return Task{}, fmt.Errorf("state: begin finish task: %w", err)
	}
	defer tx.Rollback()

	var taskState, claim string
	err = tx.QueryRow(`SELECT state, runtime_claim FROM tasks WHERE task_id = ?`, taskID).
		Scan(&taskState, &claim)
	if errors.Is(err, sql.ErrNoRows) {
		return Task{}, ErrNotFound
	}
	if err != nil {
		return Task{}, fmt.Errorf("state: read task to finish: %w", err)
	}
	if !containsString(from, taskState) {
		return Task{}, ErrTaskNotReportable
	}
	now := timeNow()
	stamp := formatTime(now)
	if _, err := finishTaskRow(tx, taskID, taskState, source, result, claim != "", stamp); err != nil {
		return Task{}, fmt.Errorf("state: finish task: %w", err)
	}
	if err := RegisterWorkResultTx(tx, WorkResult{
		SourceKind: SourceTask, SourceID: taskID, Outcome: result.Outcome, Summary: result.Summary,
	}, now); err != nil && !errors.Is(err, ErrWorkResultRecorded) {
		return Task{}, err
	}
	if err := insertTaskResultOutputs(tx, taskID, result.Outputs); err != nil {
		return Task{}, err
	}
	if _, err := tx.Exec(`DELETE FROM task_waits WHERE waiting_task_id = ?`, taskID); err != nil {
		return Task{}, fmt.Errorf("state: clear cancelled task waits: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return Task{}, fmt.Errorf("state: commit finish task: %w", err)
	}
	return s.ReadTask(taskID)
}

func insertTaskResultOutputs(tx *sql.Tx, taskID string, outputs map[string]string) error {
	for name, value := range outputs {
		if strings.TrimSpace(name) == "" {
			return fmt.Errorf("state: task result output name is required")
		}
		if _, err := tx.Exec(`INSERT INTO task_result_outputs(task_id, name, value) VALUES (?, ?, ?)`, taskID, name, value); err != nil {
			return fmt.Errorf("state: insert task result output: %w", err)
		}
	}
	return nil
}

// ReadTaskResultOutputs returns immutable accepted output values. A task with
// no declared outputs returns an empty map, never nil.
func (s *Store) ReadTaskResultOutputs(taskID string) (map[string]string, error) {
	rows, err := s.db.Query(`SELECT name, value FROM task_result_outputs WHERE task_id = ? ORDER BY name`, taskID)
	if err != nil {
		return nil, fmt.Errorf("state: read task result outputs: %w", err)
	}
	defer rows.Close()
	out := map[string]string{}
	for rows.Next() {
		var name, value string
		if err := rows.Scan(&name, &value); err != nil {
			return nil, fmt.Errorf("state: scan task result output: %w", err)
		}
		out[name] = value
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("state: iterate task result outputs: %w", err)
	}
	return out, nil
}

// retryEligible reports whether a task's current state and arms qualify for
// Retry (FS-16.R23, R25): an `interrupted` task, or one `dependency_failed`
// task parked by exhausted start attempts or an ineligible target rather than
// an arm that can never be satisfied. RetryTask enforces this exact switch,
// and ReadTask/ListTasks project its answer as `retry_eligible` on the task
// JSON so the UI reads the server's answer instead of restating the condition
// (INV §2).
func retryEligible(task Task) bool {
	switch task.State {
	case TaskInterrupted:
		return true
	case TaskDependencyFailed:
		for _, arm := range task.Arms {
			if arm.State == ArmUnsatisfiable {
				return false
			}
		}
		return true
	default:
		return false
	}
}

// RetryTask re-attempts execution without touching arms. It restores the full
// start-attempt allowance and returns the task to ready, keeping the assignee it
// already confirmed so its transcript and its attached-context membership stay
// continuous (FS-16.R23, R25).
func (s *Store) RetryTask(taskID string) (Task, error) {
	task, err := s.ReadTask(taskID)
	if err != nil {
		return Task{}, err
	}
	if !retryEligible(task) {
		if task.State == TaskDependencyFailed {
			// The two parked reasons need different repairs; retryEligible already
			// checked the arms to tell them apart.
			return Task{}, ErrRetryRequiresRearm
		}
		return Task{}, ErrTaskNotRetryable
	}
	now := timeNow()
	stamp := formatTime(now)
	res, err := s.db.Exec(`
UPDATE tasks SET state = ?, start_attempt_count = 0, attention_reason = '',
  ready_at = ?, revision = revision + 1, updated_at = ?
WHERE task_id = ? AND state = ?`+taskRunOpenClause, TaskReady, stamp, stamp, taskID, task.State)
	if err != nil {
		return Task{}, fmt.Errorf("state: retry task: %w", err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		// Either the state moved under this retry or the governing run/stage
		// closed. Both mean the same thing to the caller: it is not retryable now.
		if closed, closedErr := taskRunClosed(s.db, taskID); closedErr != nil {
			return Task{}, closedErr
		} else if closed {
			return Task{}, ErrTaskRunClosed
		}
		return Task{}, ErrTaskConflict
	}
	return s.ReadTask(taskID)
}

// taskRunClosed reports the same inherited-closure condition taskRunOpenClause
// fences with, for a caller that needs to explain a refusal, or that mutates
// inside a transaction this clause cannot be folded into. A task that no longer
// exists reads as closed. It is never a substitute for the clause on a bare
// statement: a check followed by a separate write is exactly the race the clause
// exists to close (INV §5).
func taskRunClosed(q rowQuerier, taskID string) (bool, error) {
	var one int
	err := q.QueryRow(`SELECT 1 FROM tasks WHERE task_id = ?`+taskRunOpenClause, taskID).Scan(&one)
	if errors.Is(err, sql.ErrNoRows) {
		return true, nil
	}
	if err != nil {
		return false, fmt.Errorf("state: read task closure state: %w", err)
	}
	return false, nil
}

// RearmTask replaces a task's whole arm set atomically, revalidating the graph
// inside the same transaction. An unsatisfiable arm is never repaired in place,
// so replacing the set is the repair (FS-16.R15, R23).
func (s *Store) RearmTask(taskID string, arms []TaskArm) (Task, error) {
	tx, err := s.db.Begin()
	if err != nil {
		return Task{}, fmt.Errorf("state: begin rearm task: %w", err)
	}
	defer tx.Rollback()

	var taskState, project string
	err = tx.QueryRow(`SELECT state, project FROM tasks WHERE task_id = ?`, taskID).Scan(&taskState, &project)
	if errors.Is(err, sql.ErrNoRows) {
		return Task{}, ErrNotFound
	}
	if err != nil {
		return Task{}, fmt.Errorf("state: read task to rearm: %w", err)
	}
	if taskState != TaskArmed && taskState != TaskReady && taskState != TaskDependencyFailed {
		return Task{}, ErrTaskNotRearmable
	}
	// Re-arming can put the task straight back into `ready`, so it is one of the
	// paths a closed run or stage must fence (TS-09.R42).
	if closed, err := taskRunClosed(tx, taskID); err != nil {
		return Task{}, err
	} else if closed {
		return Task{}, ErrTaskRunClosed
	}
	if _, err := tx.Exec(`DELETE FROM task_arms WHERE task_id = ?`, taskID); err != nil {
		return Task{}, fmt.Errorf("state: clear task arms: %w", err)
	}
	candidate := Task{TaskID: taskID, Project: project, Arms: arms}
	now := timeNow()
	if err := validateTaskArms(tx, candidate, now); err != nil {
		return Task{}, err
	}
	stamped, err := stampArmsFromResults(tx, arms, now)
	if err != nil {
		return Task{}, err
	}
	if err := insertTaskArms(tx, taskID, stamped); err != nil {
		return Task{}, err
	}
	stamp := formatTime(now)
	next := initialTaskState(stamped)
	readyAt := any(nil)
	if next == TaskReady {
		readyAt = stamp
	}
	columns, reason := `state = '`+next+`', attention_reason = ?`, ""
	if next == TaskDependencyFailed {
		columns, reason = taskParkColumns, parkedAttentionReason
	}
	if _, err := tx.Exec(`
UPDATE tasks SET `+columns+`, ready_at = ?, late_start = 0,
  revision = revision + 1, updated_at = ?
WHERE task_id = ? AND state = ?`, reason, readyAt, stamp, taskID, taskState); err != nil {
		return Task{}, fmt.Errorf("state: rearm task: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return Task{}, fmt.Errorf("state: commit rearm task: %w", err)
	}
	return s.ReadTask(taskID)
}

// DeleteTask removes a task and, in the same transaction, resolves the arms that
// were still waiting on it. Deletion is refused in the statement that checks it
// while the task owns a runtime claim or an unfinished release, so the row — the
// only record of that claim — outlives anything depending on it (FS-16.R18,
// TS-10.R16, INV §4/§15).
//
// A result the task already registered is deliberately not removed: it is keyed
// to its source and outlives the task, so a dependent whose arm it already
// satisfied is completely unaffected, whatever state that dependent is in.
func (s *Store) DeleteTask(taskID string) ([]Task, error) {
	tx, err := s.db.Begin()
	if err != nil {
		return nil, fmt.Errorf("state: begin delete task: %w", err)
	}
	defer tx.Rollback()

	dependents, err := queryTaskIDs(tx, armsNamingSource(SourceTask, taskID))
	if err != nil {
		return nil, err
	}
	res, err := tx.Exec(`
DELETE FROM tasks
WHERE task_id = ? AND state NOT IN (?, ?, ?) AND pending_release = 0 AND pending_yield = 0`,
		taskID, TaskStarting, TaskRunning, TaskWaiting)
	if err != nil {
		return nil, fmt.Errorf("state: delete task: %w", err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		// The check has to run on this transaction's own connection: the store
		// keeps a single connection, so reading through it while this transaction
		// is open would wait for a connection this goroutine is holding.
		var exists int
		switch err := tx.QueryRow(`SELECT 1 FROM tasks WHERE task_id = ?`, taskID).Scan(&exists); {
		case errors.Is(err, sql.ErrNoRows):
			return nil, ErrNotFound
		case err != nil:
			return nil, fmt.Errorf("state: read task after refused delete: %w", err)
		}
		return nil, ErrTaskHoldsRuntime
	}
	// Only an arm still waiting on it becomes unsatisfiable; one its result
	// already satisfied stays satisfied (FS-16.R18).
	if _, err := tx.Exec(`
UPDATE task_arms SET state = ?
WHERE kind = ? AND source_kind = ? AND source_id = ? AND state = ?`,
		ArmUnsatisfiable, ArmWorkResult, SourceTask, taskID, ArmUnsatisfied); err != nil {
		return nil, fmt.Errorf("state: park arms for deleted task: %w", err)
	}
	changed, err := advanceArmedTasks(tx, dependents, timeNow())
	if err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, fmt.Errorf("state: commit delete task: %w", err)
	}
	parked := []Task{}
	for _, id := range changed {
		task, err := s.ReadTask(id)
		if err != nil {
			return nil, err
		}
		parked = append(parked, task)
	}
	return parked, nil
}

func containsString(all []string, want string) bool {
	for _, v := range all {
		if v == want {
			return true
		}
	}
	return false
}
