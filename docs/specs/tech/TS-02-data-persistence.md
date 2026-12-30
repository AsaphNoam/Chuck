# TS-02 — Data & persistence

**Status:** Partial
**Code:** `internal/config`, `internal/state`, `internal/transcript`, `internal/index`, `internal/archive`, `internal/configsource`, `internal/contextref`
**Absorbed:** exact source mapping in the [phase archive manifest](../../archive/phases/README.md)

## 1. Scope

This spec owns durable data boundaries, file formats, SQLite ownership and migrations, transcript
storage, context-reference/grant state, and rebuildable indexes. Product-visible archive behavior
is in FS-05; federation-specific source bindings and cache rules are in TS-07. TS-11 owns the
planned disposable agent-knowledge cache and explicitly adds no JSON or SQLite authority.

## 2. Design & constraints

**R1 — Persistence is split by writer.** Human-editable configuration is JSON under
`$CHUCK_HOME` (default `~/.chuck`); machine state is SQLite; Chuck's chat runtime appends
normalized events to `sessions/{agent_id}/transcript.ndjson`. External CLI transcripts may also be
read and indexed, but are never treated as Chuck's only transcript authority.

**R2 — The server is the sole SQLite writer.** All writes flow through `internal/state`; other
packages call its methods and do not open `state.db` independently. Readers tolerate missing rows
and return typed errors rather than fabricating state.

**R3 — New and rewritten data is atomic and owner-only.** JSON updates use write-temp,
fsync/close, rename semantics in the config store. Chuck creates its home and data directories
as `0700` and creates/rewrites config, transcript, token, cache, and database files as `0600`.
Startup explicitly tightens the home directory and database; it does not recursively repair every
pre-existing descendant.

**R4 — Config file schemas are versioned.** `config.json` and `layout.json` are version 1;
`backends.json` is version 2; `config-sources.json` is version 1. Unknown future versions fail with
an actionable error. Seed operations create missing files only and never overwrite user content.

**R5 — Slug-addressed files are syntax-validated.** Role and project ids are validated before path
construction, including URL-decoded values, so dots and separators cannot construct an out-of-root
path. Existing role/project symlink files are followed by ordinary file reads; closing that
same-user symlink boundary requires a security delta and adversarial tests.

**R6 — SQLite changes are forward-only migrations.** Migrations run in order in a transaction,
are recorded in `schema_migrations`, and are idempotent on an already-current database. Code may
read older rows only through migration-compatible defaults; it must not rewrite migration history.

**R7 — Stable identity and runtime state are separate.** The `agents` identity row is durable and
keyed by `agent_id`. The `running` row is ephemeral current-process state keyed by the same id and
contains the live session/process/interface data. Session snapshots freeze launch-time composition
needed for resume and switch.

**R8 — Transcript append is ordered and durable.** Every normalized event has a per-agent monotonic
sequence and is appended as one JSON object per line. Readers skip a malformed or oversized record
when safe, report scanner/I/O errors, and always return arrays rather than JSON `null`. Readers
and writer recovery share one complete-record boundary: bytes after the last newline are a torn
append that readers never surface and writer Open truncates.

**R9 — Search data is derived and repairable.** `sessions_fts`, tracked-file, tracked-command, and
rollup projections can be rebuilt from durable identity/session/transcript inputs. Reindex preserves
the final partial turn and replaces a session's indexed content atomically enough that readers never
observe a knowingly mixed generation. Session fields committed only to SQLite — the hook-learned
native conversation ID (R54) and live effort/fast settings — are durable inputs, not projections:
reindex reads them inside each conversation's replacement transaction and restores them before
publication. Failed replay rolls back the entire replacement; an empty retained ID never replaces
the transcript's (`TestReindexRetainsSQLiteOnlySessionFields`). R56–R58 define the maintenance
mechanism without changing the authority of the retained fields or projections.

**R10 — Both FTS capabilities are supported.** Release binaries compile with `sqlite_fts5`; the
untagged test/build path must degrade to metadata `LIKE` search without surfacing a missing-module
error. When that build opens an existing FTS5 virtual table it cannot load, index write boundaries
skip only the derived FTS metadata/transcript document while still committing authoritative session
metadata, event counters, and turn rollups. A missing FTS5 module never blocks agent lifecycle.
One state-owned capability detector classifies the current `sessions_fts` object as full-text,
plain fallback, or unavailable so index writes and Archive presentation cannot disagree. Behavior
differences are explicitly specified by FS-01.R29 and FS-05.

**R11 — Message persistence is transactional.** Messages, read state, expiry, and per-turn budget
state live in SQLite. A send either stores the message and updates its budget atomically or stores
nothing; readers return newest-first bounded results as specified by FS-06.

**R13** — Project resources are opaque filesystem data at
`$CHUCK_HOME/project-resources/{project-id}/`, not JSON configuration, SQLite state, a cache,
or an index. `internal/config` owns one shared helper that validates the project id, returns the
absolute path, and ensures the parent and leaf directories exist as owner-only directories. New
directories use `0700`; existing directories retain their owner permission bits while group/world
access is removed. Validation never grants missing owner permissions to make a target usable. It
rejects a parent or leaf that is a non-directory or symlink. To prove an existing leaf is writable,
it creates and removes one private zero-byte probe; otherwise it never lists, reads, writes, deletes,
or repairs resource contents. Project creation calls this helper after validation and before writing
the project JSON, so a resource-creation failure leaves no new definition. New launch, resume, and
switch call the same helper before registration or process start; the immutable project id lets their
existing frozen `add_dirs` and system-prompt snapshot carry the identical path without a database
migration.

**R14 — Annotation events are ordinary transcript records.** A new normalized event kind
`annotation` (payload: per-annotation anchor `seq`, diff path/side/line range when present, clipped
excerpt, instruction; optional overall instruction; target descriptor) appends through the existing
per-agent transcript writer and sequence allocation, for active and inactive sessions alike. Its
instruction and excerpt text joins the session's indexed content (R9) so FS-13.R10 search works;
payload fields are append-only once shipped.

**R38 (shipped 2026-09-30) — File annotations extend the existing transcript payload additively.** The
`annotation` event keeps one list and one event kind. An omitted `anchor_kind` preserves R14's
shipped transcript/diff shape and requires its positive `seq`; `anchor_kind:"file"` instead omits
`seq` and `side`, requires a path, and carries either no line fields or a valid 1-based
`start_line`/`end_line` pair. Existing transcript records are not rewritten, and no SQLite or index
migration is added: the append-only JSON payload gains one optional discriminator, while the
existing transcript projection continues indexing only excerpts and instructions. Replay and
reindex accept both shapes permanently, so a new file annotation and an old transcript annotation
can share one durable batch without changing either record's meaning (INV §11).

**R39** — **Exact context usage is one nullable pair beside the existing percentage.** One
forward-only migration adds nullable integer `context_used` and `context_size` columns to `status`
and nullable `last_context_used` and `last_context_size` columns to `sessions`; it does not reinterpret
or replace `context_pct` / `last_context_pct`. The pair is either wholly absent or contains a
non-negative used count and positive window size. Existing rows migrate to the absent pair, which
means “raw counts unknown,” not zero. Status writes, turn rollups, session snapshots, launch/resume/
switch composition, and runtime restoration carry the percentage and optional pair together through
their existing shared shapes, so a process or server restart cannot retain one without the other.
Unrelated status writes preserve the current pair; an authoritative percentage-only context report
clears it rather than displaying stale counts beside a newer percentage. This is last-known runtime
state, not a transcript event, search document, configuration field, or new retention category
(FS-02.R62; INV §1/§2/§9/§11).

**R15 — User-originated mail rows.** The messages table accepts rows whose sender is the
reserved user identity (FS-06.R21), written only through `internal/state` by the server-side
annotation delivery path. The insert updates unread/indicator state in the same transaction but
touches no `turn_budget` row. FS-06.R8 retention applies unchanged; any needed column arrives as a
forward-only migration (R6) and must not repurpose existing sender fields.

**R16 — Turn-document search projection.** `sessions_fts` stores multiple derived
documents per agent, distinguished by an unindexed stable document id: one replaceable metadata
document plus immutable completed-turn, explicit non-turn-flush, and migrated legacy documents.
Only the current turn is accumulated in memory; a flush inserts a new document and never reads or
rewrites earlier transcript documents. A generation whose transcript closes mid-turn (Stop)
flushes and releases that text through its last committed event without changing session rollups. Live indexing and reindex use the same searchable-event and
document-flush helpers. Raw `transcript.ndjson` remains authoritative; the untagged build keeps its
metadata-only fallback and does not depend on FTS transcript documents.

**R17 — Pipeline configuration and state use the existing authority split.** Version-1
templates live in owner-only, atomically rewritten `pipelines/{id}.json`; durable run snapshots,
attempt lineage/reports, current named values/provenance, and start idempotency records live in
forward-only SQLite tables written only through `internal/state`. Pipeline-table foreign keys may
cascade within a deleted run but must not cascade into `agents`, `sessions`, transcripts, or archive
projections. The migration uses non-null JSON defaults/collection decoding, indexes for active-run
and agent-attempt lookup, and a schema-version guard test. Durable Chucky proposal records are
part of the same SQLite-owned set and are specified by R22. TS-09 owns the logical shapes.

**R18 — Effort is an additive catalog field and frozen execution data.**
`backends.json` stays **version 2**: `efforts` and `default_effort` are optional per-model keys and
the decoder ignores unknown keys, so a catalog written by a newer build still loads in an older one,
which simply resolves no effort — FS-09.R41's documented fallback rather than a corrupt read. No
migration touches the file, and seeding continues never to rewrite an existing catalog.
The resolved effort is frozen in a new forward-only `sessions.effort TEXT NOT NULL DEFAULT ''`
column beside the existing `model`, so resume and switch read it exactly as they read the model and
an unbound backend needs no federation object. Empty means "none resolved"; existing rows adopt that
value without interpretation. The federation `launch_config_json` object (v8) keeps its own
requested-versus-resolved effort record for provenance and is not the authority for what ran.
Every pipeline attempt likewise stores `effort TEXT NOT NULL DEFAULT ''` beside its backend/model;
continuation and recovery execute that attempt's frozen identity rather than re-reading a run
assignment. Empty retains the same "none resolved" meaning for existing attempts.

**R30 — Fast mode is an additive catalog field stored as two distinct
things: what was asked for, and what ran.** `backends.json` stays **version 2**: `fast` is an
optional per-model boolean and the decoder ignores unknown keys, so a catalog written by a newer
build still loads in an older one, which simply offers no fast mode — FS-09.R54's documented
fallback rather than a corrupt read. No migration touches the file, and seeding continues never to
rewrite an existing catalog.

The **requested** fast mode is durable launch input and lives with the other durable launch inputs:
`tasks.fast` and `pipeline_attempts.fast`, each declared exactly `INTEGER NOT NULL DEFAULT 0` in one
forward-only migration, mirroring how the effort columns in R18 carry a task's and an attempt's
frozen launch identity so continuation and recovery re-execute it without re-reading an assignment.

The **applied** fast mode is what the session actually ran at and lives on the agent's identity:
`agents.fast` and `sessions.fast`, same declaration, same migration. These are deliberately separate
columns from the requested ones and are never written from a launch request — a requested fast mode
the live session did not advertise resolves to applied-off (FS-09.R55), and collapsing the two would
make the archive and the dashboard card claim a speed the agent never ran at. This is INV §3's rule
in its structural form: the one-shot request gets its own field that the persistence path recording
what ran is blind to.

A third thing is neither requested nor applied: **whether the live session offers fast mode at all**.
That is decided by the session's current model, so it lives on the ephemeral `running` row as
`fast_available INTEGER NOT NULL DEFAULT 1` and disappears with that row on stop, exactly as R7
separates ephemeral process state from durable identity. It is re-decoded on every launch and resume
from the session's advertisement (TS-04.R46), so it can never survive a boundary as stale derived
state (INV §1), and the agent-state projection joins it so the chat header can distinguish "off
because this model does not offer it" from "off because the person chose it" (FS-03.R46). The
migration defaults pre-existing rows to advertised rather than unavailable: an unobserved
advertisement must fail open to the previous behavior under FS-09.R55, never to a claim that a
capable model offers nothing.

Because the chat header now changes fast mode *and* effort mid-session (FS-03.R45, FS-03.R47),
`agents.fast`/`sessions.fast` and the existing `agents.effort`/`sessions.effort` are updated together
on every apply through the same write path that switch runtime uses for the rest of the runtime
identity, so the archive projection never lags the agent (INV §2). Effort needs no new column — R18's
columns already hold it — only this second writer, which is why the live path reuses that write path
instead of adding one.
`0` means normal speed and existing rows adopt it without interpretation — which is also the correct
reading for every agent that predates this field.

**R31 — Steering availability is ephemeral session state; a held follow-up is
not persisted at all.** Whether the live session's adapter advertises the ACP steering extension is
decided at that session's handshake (TS-04.R49), so it takes R30's ephemeral shape rather than a
durable one: `running.steering_available INTEGER NOT NULL DEFAULT 0`, re-decoded on every launch and
resume, joined into the agent-state projection so the chat composer can offer **Steer** only where it
works (FS-03.R50), and gone with the row on stop. The migration defaults pre-existing rows to *not*
advertised, the opposite direction from `fast_available`: an unobserved fast-mode advertisement fails
open to the previous behavior, while an unobserved steering advertisement must fail closed to "no
Steer control", because FS-09.R26's explicit-capability rule forbids rendering a control that would
fail at the adapter.

The queued follow-up itself (FS-03.R48) gets **no** column, file, or transcript row while it is held.
It is at most one message per agent of live runtime state that dies with the process (TS-01.R29); it
enters the durable transcript and the search index through the ordinary user-prompt path only when it
is actually sent, so replay and search never contain a message the agent never received. Persisting it
would also put one-shot request data into a field the recording path reads back, which is INV §3's
rule in the same structural form R30 applies to requested-versus-applied fast mode.

**R32 — retired 2026-10-03:** Home migration helper replaced by ordinary resolution in R40.
**R33 — retired 2026-10-03:** Startup identity rewrites replaced by offline cutover R41.

**R40** — Extend the existing `internal/config/paths.go` resolver for `$CHUCK_HOME`
and default `~/.chuck` (FS-10.R26); keep tilde/absolute-path handling and all callers on that single
resolver. Do not add a legacy-home probe, mover, merger, marker, retry state or schema migration for
the rename. Ordinary startup initializes/opens only the selected home (INV §2, §10).

**R41 — retired 2026-11-27:** Offline data preservation ended with FS-10.R25's retired cutover.

**R19 — Codex's isolated runtime profile is private, managed filesystem state.**
`$CHUCK_HOME/codex/` is an owner-only Codex profile for `codex-acp` children (TS-04.R20/R21).
It contains the child's own session/history store plus a one-way managed mirror of personal Codex
setup. A private owner-only manifest records only the destination paths Chuck refreshed, so a
later source removal removes that private copy without deleting session/history data or any
unmanaged Codex state. An explicit setup allowlist, rather than a runtime-state denylist, excludes
personal session indexes, databases and WAL sidecars, logs, snapshots, temp files, and future
unrecognized runtime entries. The personal `CODEX_HOME` is never a writable destination and no
source symlink is created. The setup mirror is refreshed before each child start, not watched
continuously; a failed refresh retains the previous published profile and manifest.

**R20.** Archive state is durable at its owning boundary. A project JSON gains
`archived: false` by default; an absent key in an existing hand-edited file decodes as false. A
forward-only SQLite migration adds `agents.archived INTEGER NOT NULL DEFAULT 0` plus the project/
archive lookup index; an agent's archive flag is authoritative for its inclusion in Archive and is
not copied into its immutable session snapshot or derived search projection. The server alone changes
that flag through `internal/state`, and an archived flag is never committed while a `running` row
exists. Under TS-01.R13's exclusive project claim, project archive stops relevant pipeline runs and
processes, writes all agent archive flags in one SQLite transaction, then atomically writes the
project JSON; no process-start path can register a running row anywhere in that stop-to-commit window.
A failed final config write compensates the flag transaction before releasing the claim and returning
an error; processes already stopped remain stopped. If that atomic compensation also fails, the
project remains active, the server re-reads and publishes the resulting durable agent
flags before releasing the claim, and the error reports both the project-publication and compensation
failures; any agents that remain archived are coherent independent agent archives rather than hidden
partial state. Restore reverses only the requested project or agent flag/config state. Existing
`layout.json` and a `default_project` that names the project are unchanged: the default becomes a
dormant preference under FS-04.R36, while project cards and scoped dashboards add no new persisted
layout or migration.

**R21 — Appearance is an additive version-1 config preference.**
`config.json` gains optional string `appearance_skin`; an absent or empty value means Core, while
the first supported skin id is `sky-grove`. The Settings path writes `sky-grove` for that skin and
clears/omits the field for Core through the existing config store, so R3's owner-only atomic rewrite
and ordinary hand editing apply. No SQLite row, migration, cache file, project/session field, seed
rewrite, or config-version bump is
introduced. `internal/config` owns the finite write-time validation set; a syntactically valid but
unknown value from a hand edit remains readable so the UI can fall back and explain it rather than
classifying the whole version-1 document as corrupt. Older files decode to Core without rewrite;
Core is never inserted into the manifest as if it were a skin id.

**R36 (shipped 2026-09-23) — Studio reuses the appearance field without a migration.**
`studio` joins the finite write-valid `appearance_skin` values in the existing version-1
`config.json`. Its selection survives the same owner-only atomic rewrite and later reads as
`studio`; older, empty, and unknown hand-edited values keep R21's Core fallback behavior. No
second preference, schema version, SQLite row, launch snapshot, project/session field, or retained
visual data is introduced (FS-12.R42, TS-08.R61).

**R62 (shipped 2026-10-31) — Boring Night reuses the appearance field the same way.**
`boring-night` joins the write-valid `appearance_skin` values with R36's semantics; no migration,
schema version, or second preference is introduced (FS-12.R72, TS-08.R151).

**R37 — Remote control persists paired devices, two preferences, and owned secrets.**
A forward-only migration adds `remote_devices`: text `id` primary key, `name`, unique `token_hash`
(SHA-256), `node_stable_id`, `node_login`, `paired_at`, `last_seen_at`, and nullable
`push_endpoint`, `push_p256dh`, `push_auth`, integer `push_enabled`, and `push_state`
(`active`/`expired`). Revoke and unpair hard-delete the row; nothing else about a device is
retained. `config.json` version 1 gains optional booleans `remote_enabled` and `keep_awake`
(absent = false) under R3's owner-only atomic rewrite with no config-version bump. The embedded
Tailscale node state lives in `$CHUCK_HOME/remote/tailscale/` (`0700`) and the VAPID key pair in
`$CHUCK_HOME/remote/vapid.json` (`0600`). Pairing codes and pending requests are memory-only and
lost on restart. The phone's "since you last looked" time lives only in the phone's own storage
(TS-13.R10, R7, R8, R11).

**R22 — Chucky proposal records are authoritative, consumable, and
bounded.** A forward-only `pipeline_proposals` table is the durable authority for the Pipelines
approval surface: content-addressed `proposal_id`, kind, digest, non-null canonical `payload_json`,
`created_at`, and `consumed_at`. A record is committed before its MCP tool reports success. Because
`proposal_id` is content-addressed, an id conflict is the same record being proposed again: the
payload and digest are already identical, and the conflict refreshes `created_at` and clears
`consumed_at` so exactly one pending offer exists — the payload a caller received is always the
payload the approval surface holds. `consumed_at` is empty until the exact mutation the proposal
describes commits and is then set once; existing rows adopt the empty value and stay pending, and
only pending records are listed. Each write applies a newest-first retention bound in
the same transaction, so a never-approved backlog cannot grow without limit. The table carries no
foreign key: proposal records neither cascade into nor out of runs, templates, agents, sessions,
transcripts, or archive projections, so deleting a run or template leaves them alone. TS-09 owns the
logical payload shapes and the lifecycle's product meaning.

**R23 — Activations are durable, payload-free operational control.** A forward-only
migration adds:

```sql
CREATE TABLE activations (
  activation_id TEXT PRIMARY KEY,
  agent_id      TEXT NOT NULL REFERENCES agents(agent_id) ON DELETE CASCADE,
  kind          TEXT NOT NULL,
  state         TEXT NOT NULL,
  claim_token   TEXT NOT NULL DEFAULT '',
  created_at    TEXT NOT NULL,
  claimed_at    TEXT,
  attempted_at  TEXT
);
CREATE UNIQUE INDEX idx_activations_one_pending_mail
  ON activations(agent_id) WHERE state = 'pending' AND kind = 'mail';
CREATE INDEX idx_activations_pending
  ON activations(state, created_at);
```

The only accepted `kind` in this change is `mail`; its accepted states are `pending`, `claimed`, and
`attempted`. Types and state methods validate both vocabularies rather than treating arbitrary
strings as executable work. The row contains no source payload and has no association with a live
pid/session/generation. Message insertion by either MCP or the reserved user sender and
`EnsurePendingMailActivation(agent_id)` share one SQLite transaction, with the mail-only partial
unique index as the final concurrency guard. `delivered_via` remains readable message provenance
for compatibility but no longer owns activation/wake scheduling. The table name and stable identity
reserve a shared control-plane concept; the mail-only index is not a universal `(agent_id, kind)`
coalescing contract. Before another kind is valid, its owning specification must define whether it
needs a stable source/work id, multiple independent pending rows for one agent, or another
kind-specific uniqueness key, and add the required forward migration/index.

Claim and transition updates match both `activation_id` and a newly minted `claim_token`; a delayed
worker cannot mutate a later claim. For `mail`, a live pre-attempt release and startup recovery both
delete a claimed row when another pending mail row already coalesces that agent, otherwise restore it to
`pending`; an ineligible recipient deletes its matching pre-attempt claim, while
`attempted` rows are recognized as non-replayable and deleted. The live mail handler likewise
deletes attempted rows after their bounded handoff. This is reconciliation metadata, not retained
history: it has no user-configurable TTL, archive copy, transcript/FTS projection, API/SSE
representation, or cascade into messages. A pending `mail` row with no unread source mail may be
deleted without inference. Future kinds own their retry and durable-start transition; they do not
inherit this cleanup policy merely by using the table.

The migration creates one pending `mail` activation for each agent that has unread legacy mail still
marked `delivered_via = 'pending'`, coalescing all such rows. Legacy `nudge`, `poll`,
`wake_attempted`, and `wake_failed` rows are not backfilled because they already crossed or consumed
the old attempt boundary; reactivating them on upgrade would duplicate work. Message read/hard
retention and turn-budget rows remain unchanged.

**R24 — Context references, direct grants, and personal preferences
have separate durable rows.** One forward-only migration adds the logical shape below (the
executable migration may use equivalent check constraints and indexes):

```sql
CREATE TABLE context_references (
  context_ref_id      TEXT PRIMARY KEY,
  source_kind         TEXT NOT NULL,
  source_agent_id     TEXT NOT NULL DEFAULT '',
  first_seq           INTEGER,
  last_seq            INTEGER,
  pipeline_attempt_id TEXT NOT NULL DEFAULT '',
  created_at          TEXT NOT NULL
);
CREATE UNIQUE INDEX idx_context_ref_transcript
  ON context_references(source_agent_id, first_seq, last_seq)
  WHERE source_kind = 'transcript_span';
CREATE UNIQUE INDEX idx_context_ref_pipeline_report
  ON context_references(pipeline_attempt_id)
  WHERE source_kind = 'pipeline_attempt_report';

CREATE TABLE context_grants (
  grant_id             TEXT PRIMARY KEY,
  context_ref_id       TEXT NOT NULL REFERENCES context_references(context_ref_id),
  granted_by_agent_id  TEXT NOT NULL,
  granted_to_agent_id  TEXT NOT NULL REFERENCES agents(agent_id) ON DELETE CASCADE,
  label                TEXT NOT NULL DEFAULT '',
  description          TEXT NOT NULL DEFAULT '',
  created_at           TEXT NOT NULL,
  updated_at           TEXT NOT NULL,
  revoked_at           TEXT,
  UNIQUE(context_ref_id, granted_by_agent_id, granted_to_agent_id)
);
CREATE INDEX idx_context_grants_recipient
  ON context_grants(granted_to_agent_id, revoked_at, updated_at DESC, grant_id);

CREATE TABLE context_grant_preferences (
  grant_id    TEXT PRIMARY KEY REFERENCES context_grants(grant_id) ON DELETE CASCADE,
  hidden_at   TEXT
);
```

State types validate the closed source-kind vocabulary and its kind-specific locator shape: a
transcript span has one source agent and positive ordered sequence bounds and no attempt id; a
pipeline report has one attempt id and no transcript locator. The partial unique indexes are the
concurrency guard that canonicalization returns one reference for one locator; label, description,
grant, target, personal state, and creator are deliberately absent from that key. Reference rows
contain no copied transcript/report content and have no foreign key to source agents, sessions,
pipeline runs, or attempts, so deletion leaves an honest tombstone rather than cascading or aliasing
the id. References and grants have no owner-management or automatic-retention path in this feature;
an active direct grant persists until grantor revocation or the defensive recipient cascade. This is
the deliberate FS-15 §6 lifecycle policy, not missing janitor wiring.

One active-or-revoked grant row exists per reference/grantor/recipient triple. Sharing that triple
again updates its presentation, clears `revoked_at`, and clears the recipient's hidden preference in
one transaction rather than adding duplicate list entries. Grantor ids are retained logical
provenance without a foreign key. A recipient-row deletion defensively cascades only its grants and
preferences; this feature adds no agent-deletion product operation. Revocation changes only the
grant row; hiding changes only the preference row. Every
mutation matches the caller-derived grantor/recipient identity as applicable, and multi-row
canonicalize-plus-grant operations are atomic (INV §5/§15). No backfill is needed.

- **R25** — One forward-only migration adds the durable task domain: `tasks`,
  `task_arms`, `task_attachments`, and a `work_results` registration unique per source, plus a
  nullable `source_id` on `activations` with a partial unique index for the `dependency` kind, which is
  the kind-specific uniqueness key R23 requires before a second kind is valid. Arms and attachments
  cascade from their task; agent ids, pipeline run ids, and context reference ids stay logical
  references without cascades, so deleting an agent, run, or reference never deletes task history and
  deleting a task never reaches into agent identity, transcripts, the archive, a pipeline run, or a
  canonical reference. Shapes and ownership are specified in TS-10.

- **R26** — One forward-only migration adds the partial read index used by the
  pipeline delegated-agent projection (TS-09.R28):

  ```sql
  CREATE INDEX idx_tasks_project_creator_created
    ON tasks(project, created_by_agent_id, created_by_generation, created_at DESC, task_id)
    WHERE created_by_kind = 'agent' AND assigned_agent_id IS NOT NULL;
  ```

  It adds no column, row, foreign key, write authority, or retention behavior. The predicate matches
  the projection exactly: person-created work and agent-created work that has no assigned agent can
  never produce a delegated-agent card. Migration and query-plan tests prove that the targeted read
  uses this index and does not regress to scanning every task retained by the project.

- **R27** — One forward-only migration adds the `project_worktrees` ownership table
  (shape and rules in TS-12.R2/§3). The `project` column is a logical, non-cascading reference
  exactly like R25's task references: deleting or archiving a project never cascades here, and only
  the explicit consented deletion flow removes a row. The project config files additionally accept
  optional `base_branch` and `setup_command` fields (FS-04.R45) and a server-owned `group_order`
  list (FS-02.R94), which deleting the project removes; absent fields read as empty and
  legacy files stay valid unchanged.

**R28 — The turn budget is an additive version-1 config value, and nothing else
in this change persists.** `config.json` gains optional integer `message_budget_per_turn`
(FS-04.R46); an absent, zero, negative, or non-numeric value means the shipped default, so an older
file decodes without rewrite and a hand edit that is syntactically valid but out of range remains
readable rather than classifying the whole version-1 document as corrupt. `internal/config` owns
that write-time validation set, and R3's owner-only atomic rewrite applies unchanged. No SQLite row,
migration, cache file, project/session field, seed rewrite, or config-version bump is introduced.

**R29 — A proposal record is a claimed state machine over one row, and
retention is blind to which state it is in.** Migration 22 adds `declined_at TEXT NOT NULL DEFAULT
''` to `pipeline_proposals` (R22), the same empty-is-unset convention migration 15 gave
`consumed_at`; existing rows adopt the empty value and stay exactly as pending as
they are. The row's states are *pending* (`consumed_at` and `declined_at` both empty), *declined*
(`declined_at` set), and *consumed* (`consumed_at` set); Delete is a hard row delete, not a fourth
state, so a deleted record leaves no tombstone and a later identical proposal inserts a new row
(FS-14.R49/R50). Every transition is a single conditional statement whose `WHERE` names the state it
expects, and the caller decides from the rows it affected rather than by reading first and writing
after (INV §5): a decline matches `consumed_at = '' AND declined_at = ''`, a delete matches
`declined_at != '' AND consumed_at = ''`, and consumption matches `consumed_at = ''` alone — which is
what lets an approved mutation consume a record another tab already declined, the ordering FS-14.R57
chose. Delete names the unconsumed state too because that same ordering leaves `declined_at` set on
a consumed row: a delete claiming a decline alone would erase the record the approval consumed
instead of losing with the durable consumed state FS-14.R49/R57 require it to report.
Zero affected rows is the loser of a race and is reported as the state the row is actually in, never
as success and never as a failure to write. Consumption stays keyed by the content-addressed id
(TS-09.R26), so no proposal id travels through the template or start API and the approval path is
unchanged apart from the state its claim may overwrite. R22's newest-first retention bound is
unchanged and deliberately state-blind: it orders by `created_at` and prunes the oldest records over
the bound in the same write transaction whether they are pending, declined, or consumed, so a
declined backlog cannot outlive the bound and no state can pin a row forever. Nothing else about
R22 changes: the table still carries no foreign key, still cascades in neither direction, and TS-09
still owns the payload shapes and the lifecycle's product meaning.

The rest of this change deliberately persists nothing: the approval exemption is derived from code
and applied as a runtime parameter (TS-01.R27), a pending permission request stays process-lifetime
state as it already is, and the awaiting-approval attention value is derived rather than stored
(TS-09.R29). The `pipeline_attempts` and run tables are untouched, so no migration is written and
no existing durable field changes meaning.

**R34 — Deferred mail extends the inbox and existing turn budget.** (shipped 2026-09-13)
Add `messages.wake` (boolean, non-null default true); an additive SQLite migration preserves
existing mail and treats it as waking. Add nullable `inline_delivery_turn_key` and the `inline`
delivered_via value for confirmed inline receipt; preserve existing poll provenance and read_at
when explicit reading already won. Do not use `delivered_via` as wake intent. The shared insert
transaction retains outbound charging and creates/coalesces a mail activation only for waking sends.
No coordinator-specific table, intervention transaction or mailbox-transfer mechanism is added.

Extend the existing per-agent turn-budget record with a fresh globally unique `delivery_turn_key`
and `inline_message_ids` (at most 15 ids, encoded as a JSON array). Reset both with the ordinary
budget reset; do not use the process-local turn sequence alone as a restart-safe identity. One
state transaction selects unread recipient mail in TS-04.R53 order, stores the selected ids and
increments inbound usage once per selected message. It leaves messages unread until confirmation.
No provider call occurs if this transaction fails. Reuse this record instead of adding receipt rows
or a mail execution queue. The preparation is idempotent for its delivery key, not a second reset.

Default unread `check_messages` excludes ids reserved for the current turn. An explicit history
read may return them and retains normal mark-read/delete semantics, but does not charge those
already reserved ids again in that turn. Other messages keep the existing budget rules. Selection,
manual reads and budget changes serialize through the state layer. Successful inline settlement
requires the matching agent/delivery key, marks only surviving selected rows read, records inline
provenance and its receiving key on newly read rows, preserves an existing read_at, and clears the
reserved ids in one transaction. A repeated or stale settlement
cannot affect a new turn. Failed/uncertain settlement clears reservations without marking unread
rows read; after process restart or the next budget reset, stale reservations are discarded and
unread content is eligible again. This recovery creates no activation. Rows are bounded to one
budget record per agent with at most 15 reserved ids and follow existing budget cleanup. If a
confirmation commit itself fails or is uncertain, do not attempt a separate reservation-clear write;
leave recovery to restart/next reset and never undo a read that may already have committed.

The janitor excludes unread deferred messages from the seven-day hard expiry. Read deferred mail
expires 24 hours after read_at, independent of its creation age. Waking mail retains both existing
expiry rules. Existing explicit delete operations retain their semantics. Use indexed bounded batch
selection, not an in-memory inbox scan; durable unread mail may accumulate but prompt memory cannot.
FS-06.A20–A25 verification includes restart before/after preparation and confirmation, stale callback
after a new turn, concurrent manual reads, no double charge, and a clock advanced past seven days.

**R35 — Activity scope and fork lineage stay inside existing session authority.** A
schema migration adds nullable `sessions.forked_from_agent_id`, `forked_from_seq`, and a bounded
`runtime_capabilities_json` snapshot. The source foreign identity is informational rather than a
cascading foreign key: deleting or archiving either agent never deletes the other agent's session,
transcript, index or provider history. Capability JSON accepts only Chuck's boolean vocabulary,
defaults to false for old rows except image input and fork, which remain unknown when their
boolean key is absent, is replaced after each successful handshake (which always records explicit
image-input and fork booleans), and is never an oracle for a new peer that fails to advertise the
capability. Unknown image input and fork remain absent when reserialized; explicit false remains
false. Malformed snapshots retain unknown image input and fork and false operation flags.

Durable normalized events add optional `activity_id` and `parent_activity_id` fields and the event
kinds `activity_started`, `activity_state`, `background_task_state`, `file_report`, and
`fork_boundary`. Identifiers and names are length-bounded at decode; child activity state is the
declared enum `active|completed|failed|stopped|disconnected`, and task state is the declared enum
`running|completed|failed|stopped`;
`file_report` retains only validated in-scope paths, completeness/truncation facts, uncertainty and
the request id, never file content. The transcript/index projection treats child conversation events
as the parent agent's ordinary turn material, hides lifecycle/file-report records from prose search,
and uses stable `(agent_id, activity_id, tool_call_id/task_id/request_id)` identities to make live,
paginated-load and resume replay idempotent. Reasoning and plan updates never reach the writer,
SQLite, FTS, tracking or reindex.

`transcript.CloneCompletedPrefix` is the sole clone builder. Under a source lifecycle claim it reads
through the last durable root `turn_end` and omits source `session_meta` and annotation records,
carrying visible conversation/backend-switch and completed child/task events. The target's own
session metadata is written by the normal launch path. Only after native fork success does the
runtime write the prefix into the target transcript, rewriting `agent_id` and resequencing under the
target, index it through the ordinary per-event path, and append one source-link `fork_boundary`
event, which also closes copied running background tasks. Copied user/assistant text is
intentionally searchable under both independent agents, and reindex rebuilds the same rows from the
target transcript. Any failure after the fork is created deletes the forked provider session,
discards the target transcript, removes its index rows and rolls back the partial agent rows, so
no half-copied clone survives (INV §3/§9/§15).

**R42** — Forward migrations add TS-14's room/member/attempt/entry/activity/input records
through the existing sole state writer. Room retention has no cascading agent/project foreign keys;
source identity/cwd snapshots survive deletion. Publication, completed count, delivered read
checkpoint and control progression share one transaction. The generic activation references an
attempt without becoming room history. Commit setup/dispatch intent before provider effects and
publish SSE only after durable mutation; no agent-written canonical file or second DB writer.

**R43 — The persona default upgrades once without changing public schemas.** For
FS-04.R54–R55, the config store owns one installation-local completion file
`$CHUCK_HOME/default-persona-upgrade.json`, containing only `{ "version": 1 }`. It is internal
bookkeeping, excluded from configuration APIs and agent context; no SQLite table or config/Role
schema version changes. Reuse R3's atomic owner-only JSON writer, not a generic migration registry.
Dashboard preparation performs the upgrade after `SeedIfAbsent` and before serving or consuming
effective configuration. A missing marker means pending; a valid marker means complete; a corrupt,
unreadable or unsupported marker is an actionable startup error, never treated as completion.

Read valid configuration first. With no completion marker, change only `default_role:"implementer"`
to `"default"`; preserve every other preference. Before that change, read Default and require
empty persona text, inherited permissions and awareness on under FS-04.R55/R57; an occupied custom definition is an
actionable startup conflict. Ensure the role exists before writing the preference, then publish
completion only after the config write succeeds. For an already non-Implementer default, publish
completion without rewriting configuration. A missing/corrupt/unreadable config retains existing
warning/fallback behavior and is never overwritten or marked complete; retry when it becomes
readable. Role, preference or completion write failures stop startup with the concrete error before
the server accepts edits; retry uses the current durable state. A crash between preference and
completion writes safely retries from the now-valid Default preference. Successful completion
survives role deletion/reseeding and later explicit default changes, including back to Implementer.
The marker contains no agent data and lives with the installation; only removal of the home or
deliberate removal of that internal file resets this upgrade. Existing frozen sessions, role files
and explicit task/pipeline/room assignments are outside its write set. This narrowly supersedes
R4's no-overwrite rule for the user-approved legacy preference change.

**R44 — Chuck awareness is one frozen session value.** FS-04.R56/FS-18.R20 add optional
`chuck_aware` to the ordinary Role JSON: absent/null resolves true; an explicit boolean is preserved.
Existing files are not rewritten to add it, and seeding sets the internal empty default aware.
One forward SQLite migration adds `sessions.chuck_aware INTEGER NOT NULL DEFAULT 1`, restricted
to boolean values; legacy rows keep awareness on. `SessionSnapshot`, all session read/list scans,
session upserts and both chat/terminal metadata writers carry the resolved value alongside the
existing frozen prompt and permissions. Normal launch resolves it once from the chosen persona;
resume/wake/switch read the stored value, not the current Role file. Clone copies the source value
through an internal launch option; no public creation override or second session writer is added.

The existing `session_meta` JSON gains optional `chuck_aware`; current writers explicitly encode
both true and false. Absence/null in legacy transcript metadata means true, not Go's zero-value
false. Indexer upsert and replay/reindex share that normalization so rebuilding an old session
cannot silently opt it out or lose an explicit false. The SQLite snapshot remains resume authority;
do not store awareness only in transcript JSON or overload federation `launch_config_json`.
New process metadata retains the stored choice even after persona edits. Existing history is not
rewritten, the session/role deletion lifetime is unchanged, and no new private retention store is
introduced. Update executable migration/version guards and independent legacy/reindex tests under
R12/INV §17; verify explicit false through durable storage, metadata, reindex and lifecycle recovery.

**R46 (implemented 2026-10-13) — Attachment bytes are immutable conversation artifacts.** For FS-03.R81–R86,
store originals beneath `sessions/{agent_id}/attachments/{attachment_id}/`, with server-generated
opaque identifiers and fixed internal filenames, never client path components. Each descriptor
contains `id`, display `name`, verified `mime_type`, `size`, SHA-256, and `kind:image|file`.
Directories/files use R3's owner-only durable writes; image data never enters NDJSON, SSE or SQLite
as base64. Persist files before publishing a durable event referencing them. Storage/admission
failure before acceptance rolls back newly owned files; failure after acceptance is a delivery
outcome, never a retryable response that could repeat consumption (INV §15).

**R47 (implemented 2026-10-13) — Attachment ownership survives history operations.** Keep accepted attachment
descriptors in the exact user event or assistant-image event that owns them. Archive, Stop, resume
and runtime switch preserve blobs; conversation deletion removes its owned files before its durable
identity, so a failed byte cleanup leaves the conversation owned and the deletion retryable. Clone copies
only blobs referenced by copied transcript events and gives the clone independent ownership, so
deleting either conversation cannot break the other. Reindex projects message text and filenames
through the canonical transcript projector; it never OCRs images, parses arbitrary binary files,
or indexes encoded payloads. Missing/corrupt blobs are per-item errors, not transcript failure.
Durable attachment-bearing request receipts are keyed by `(agent_id, request_id)` with payload hash
and acceptance/delivery state; duplicates replay the same result, conflicting reuse is refused.
Receipts own accepted blobs before a user event exists, including host-held messages. Migration 51
upgrades checkpoint-50 receipt rows in place, preserving their contents while adding the `prepared`
state and larger bounded recovery JSON. `prepared` means no provider frame was released and may be
offered for explicit recovery after restart; `unknown` after submission remains ambiguous and is
never automatically redelivered. Provisional blobs have durable pending markers; startup prunes
only unreferenced blobs that still carry a pending marker, except for the superseded queue
uploads in R73. Retained blobs remain untouched if an
older transcript is corrupt, because ownership recovery fails closed. Startup recovery is
per conversation: an owned blob is retained without byte validation, and a conversation whose
ownership cannot be enumerated keeps its copies and is logged, while other conversations and new
attachment uploads proceed. Withdrawal,
Stop, crash, archive and host restart release a held message for explicit recovery instead of
deleting its bytes or automatically delivering it. Transfer to a transcript event retains the same
immutable descriptors. Released/failed receipts keep their copies until conversation deletion;
pre-acceptance temporary files are removed on every exit and stale temporary files on startup.
The latest released held attachment message is exposed for browser recovery until explicitly
recovered/dismissed; newer composer drafts are never overwritten. This adds no durable runnable
queue. Recovery must not redeliver an ambiguously consumed provider request.

**R48 — A history handoff bridge belongs to its native conversation.** A forward-only migration
adds `sessions.history_primer` (default empty, at most 32,000 UTF-8 bytes), mirrored in optional
`session_meta.history_primer` for reindex. Resume and native switches carry this bridge separately
from frozen `system_prompt`; process-start composition appends it once. A new primer handoff
replaces it, actual fresh session creation clears stale usage, and agent deletion releases it.
Old snapshots decode as no bridge. Clone retains the source bridge with its native fork.
`session_meta.reset_context` explicitly resets saved usage for fresh native contexts, including
on transcript replay; a successful native load retains saved usage regardless of an echoed ID.

**R49 — Peer reads copy no durable source; Stop approvals are process-lifetime state.**
For FS-06.R39–R44/TS-04.R93–R95, read the existing append-only normalized transcript, using a
fixed complete-file prefix and sequence boundary carried in the cursor. Allocate no copied
transcript, context reference, grant, mailbox row, new config field or SQLite approval table.
Source archive/Stop does not expire a cursor; missing/replaced/truncated prefixes are reported,
never remapped to a provider-native source. Read results can enter the caller's ordinary recorded
tool history; this is not a separate source snapshot or retention policy.

Pending host Stop approvals live only in the current runtime's bounded permission registry.
Normalized `permission_request` gains an optional `origin:"chuck_peer_stop"`; its id and
server-derived target/requester metadata are persisted for presentation, never as executable
approval. Existing events without origin retain their meaning. On restart or generation end,
historical unresolved host prompts are non-actionable and explicitly cancelled through ordinary
permission reconciliation; no restart sweep executes or replays a stop. A requester crash records
`permission_resolved:"cancelled"` for each open host request before its fatal turn end.

Reuse normalized permission/resolution, tool result and `notice` records for audit, with no second
journal. Before signaling the target, durably append/sync the user's approval and an attributed
target notice saying a stop was approved/requested, without claiming completion. Reuse one
notice-append helper through the owning transcript writer; stopped/terminal paths append only
under the target lifecycle claim after ensuring there is no competing writer. After execution,
append the confirmed completion or explicit failure/uncertainty before claiming success to the
caller. If pre-effect persistence fails, do not stop; if post-effect persistence fails, return
`peer_stop_failed` with the known/unknown effect and never offer automatic retry. An abrupt exit
between intent and completion leaves an honest approved request, not a fabricated successful stop.

Peer notices add optional `{peer_stop:{request_id, requester_id, target_id,
phase:"approved"|"stopped"|"failed"}}` to the existing bounded notice shape. Request ids are
opaque host ids of at most 128 bytes; ids are exact Chuck identities; title/description retain
TS-04.R80's 256/2,000-rune bounds. All notice producers validate the optional metadata before
serialization; provider payloads cannot mint host-origin approval/audit metadata. Deduplicate
append retries by request id plus phase. Notices retain existing metadata-only search/preview
classification, replay and retention. A no-op never gets a stopped notice. FS-06.A29–A32 verify
pre/post-effect storage failure, crash boundaries and truthful replay as well as normal execution.

**R50 (implemented 2026-10-17; migration 54, `internal/state/quota_checks.go`) — Quiet quota checks extend the single bounded recovery row.** For FS-01.R48–R51
and TS-10.R45–R47, use a forward-only migration to extend TS-02.R45's existing `quota_intents` row
with the recovery-chain identity, `next_action:continue|check`, `checks_started` (0..6), bounded
normalized reset provenance and separate check-start/session/cleanup receipts. Bound opaque ids
to 256 bytes and provenance to closed enums plus UTC instants; store neither credentials, raw
error data, check prompts/replies nor a history of attempts. Existing source-owner/continuation
receipts keep their meaning. A check receipt cannot satisfy an original-work `provider_started`
or successful-continuation receipt. Compare chain, episode, revision and attempt token in the same
transaction when claiming, charging allowance, recording results or accepting renewal from the
admitted continuation tuple. The new scheduled-state validator permits a future check due time
without a reset; actual reset schedules still require reset plus the safety buffer.

Migration preserves old quota states, initializes allowance to zero, and leaves
unknown/cancelled/disabled records inert. It never arms old rows. An existing known-reset due
time is raised only if needed to meet reset plus 60 seconds; later due times remain unchanged.
Keep the indexed due query and
one active obligation per conversation; check failure replaces its bounded summary, not a new
task/history table. Enforce new reason/action/count constraints in SQLite and state APIs. Retain
the latest record until conversation deletion as before. New episodes and cancellation preserve
an outstanding exact check-cleanup reference until resolved, without carrying its authorization
into new work. Deletion/cancellation arrange exact
pending probe cleanup before dropping its reference: conversation deletion refuses
(`ErrQuotaCleanupPending`) while an unresolved reference exists, rechecked inside the delete so a
concurrently recorded probe keeps its owner; an in-flight ephemeral cleanup context may
outlive removal of the UI entry but cannot authorize continuation. Claude sessions use native
non-persistence; the operator accepts explicitly named Codex native archived probe sessions under
FS-01.R51. Do not purge those archives or promise permanent deletion. Existing transcript notice
retention is unchanged. FS-01.A32/A34 exercise migration, no budget reset, teardown and crash gaps.

**R51 (implemented 2026-10-18; migration 55) — A launch task stores its requested group.** For
FS-16.R50, `tasks.group_name TEXT NOT NULL DEFAULT ''` holds the normalized project group beside the
other durable launch inputs (R30), so a task admitted after restart launches into the group it was
created with. Empty is ungrouped; existing rows adopt it unchanged.

**R52 — Canonical journal outcomes are explicit.** TS-01.R39 keeps the normalized
NDJSON format and event vocabulary; no rewrite/renumber of historical records is authorized.
Internal commit result distinguishes `not_written|uncertain|committed` (complete append and
required sync) and independently `index_ok|index_degraded`. Uncertain partial/sync outcomes
reserve their in-process identity and prohibit automatic re-emission/provider replay. Repair uses
the existing complete-record/torn-tail reader; missing output is represented by a durable bounded
history-gap notice, never invented deltas. Latch uncertainty before another commit; repair validates
the complete tail, truncates only a torn suffix and records one gap notice using the reserved next
identity without reusing an accepted sequence. Persist bounded history health/reason and reserved
sequence in SQLite session metadata through a forward migration, independently of the failing log.
Desktop and paired-phone chat transcript hydration pin the file prefix, then consult the journal
before folding or replaying it. While degradation awaits recovery, exclude the uncertain sequence
and its suffix, even when the file contains a complete line at that sequence.
Before a writer can admit native work or an inactive mutation, persist an open-writer generation/
operation marker; clear it only after clean final flush. A surviving open marker after restart
requires tail validation and explicit gap recovery even if recording the later failure also failed.
Failure to persist that initial marker refuses admission. Absence of legacy health is unknown;
validate rather than assume a clean shutdown. No raw filesystem/provider
error crosses the API. Successful canonical append is not downgraded by derived-index failure;
retain bounded repair eligibility until projection succeeds. Room source references are accepted
only for committed canonical records; task/room/result authority remains in its existing tables.

**R53 — Sessions retain a versioned effective execution contract.** Add a nullable
`execution_contract_json` to session snapshots through a forward migration. Version 1 records:
catalogue backend/model key; provider/backend type; `model_choice:{kind:native|explicit,id?}`;
resolved effort and applied fast; effective permission choice; supported setup root/profile and
provenance; personal auth-origin selector (never credentials); and owned native session-home
reference. Ordinary continuation copies it unchanged except existing explicitly applied controls.
Record requested fast separately from applied identity using current semantics. Frozen prompt,
history bridge and process-only guidance retain their current distinct fields/lifetimes.

Old rows remain null/unknown. Derive a contract only when the old frozen metadata unambiguously
proves the original selection kind. A legacy unbound launch or explicit switch proves an explicit
catalogue-key choice whose provider id was never recorded; by human decision (2026-10-20) its
first continuation takes the catalogue's current provider id for that key and freezes it, because
refusing would strand nearly every pre-contract conversation. Any other ambiguous legacy resume
requires the existing explicit configuration-refresh path or a new conversation; never silently
relabel/rewrite native history or choose another model/account. New native fork copies its source
contract; a transient fork/check plan is not stored as user configuration. No raw native config,
auth file, token or full environment is added to the contract.
*Implementation:* migration 58 adds `sessions.execution_contract_json` (`state.ExecutionContract`),
written through `session_meta`; a record without one keeps the stored value. `continuedContract`
(`internal/server/contract.go`) is the one continuation seam for resume, wake, pipeline resume,
switch, rollback, clone and the stopped-agent quota check; a clone also keeps the source's frozen
permission choice. Legacy derivation: native inheritance is proven by the frozen launch
object; an unbound launch or an explicit switch proves an explicit catalogue-key choice, whose
provider id is the catalogue's at first continuation (no other evidence exists) and is frozen
from then on. A bound launch with neither mark refuses `422 source_invalid` before registration
or switch teardown; resume with latest setup derives a new contract. Requested fast is the
launch value (`LaunchSpec.Fast`); the runtime replaces the contract's fast with the negotiated
value before metadata persistence, and continuation records the agent's applied fast and effort.

Bound Antigravity sessions retain the source approval identity, the digest of the approved
setup at the saved scope, and the provider model ID confirmed by the admitted ACP session
under TS-07.R22. The confirmation is distinct from the model choice sent at startup. Applying
or resetting a binding override does not change the recorded source approval or the frozen
choice. No per-file fingerprints or native labels enter this contract.

**R54 — Persist process proof and terminal native identity at their owning boundary.**
Extend running rows forward-only with a versioned process proof: actual process birth value at
platform precision, positive PID/PGID, existing generation and bounded driver IDs/machine handle.
Keep process birth distinct from row `started_at`; capture it from the owned native process, not
a clock guess. New orphan signals compare that exact current proof immediately before each
destructive action. No claim of atomic identity-and-signal is made on platforms lacking that
primitive; unknown/mismatch fails closed. Do not manufacture proof for legacy rows.
*Implementation:* migration 56 adds `running.process_birth_us` (kernel birth of the dedicated group
leader, unix microseconds; `0` is unknown). The PID column names that leader, so PGID equals PID.
A token-bound `running` hook that changes the PID resets birth to unknown. Migration 105 adds
`boot_id` and `start_ticks` to running, terminal startup and fork records. These fields
identify the Linux proof format. Linux compares both kernel values exactly across restart
and WSL clock corrections. A live PID with only a legacy wall time remains unverified.
Darwin keeps the exact microsecond comparison. Terminal bootstrap, sidecar and edit
receipts use the same platform proof. A recorded leader that is gone while its group ID still has members is
leaderless: its continuity cannot be proved, so Stop refuses and reconciliation retains the row
until the members are gone. A live terminal Stop that cannot prove its group refuses and keeps its
view, row and registry claim; only a confirmed exit (never an unreadable birth) runs exit
cleanup, and an xterm child is re-proved and never signaled after it is reaped. A token-bound
SessionStart with a nonempty ID updates `sessions.last_session_id` in the same transaction as the
running row; because the CLI can post it before the launching server writes that row, the hook
poster retries a 401 SessionStart within a bounded ~3 s window; terminal teardown and orphan reconciliation delete running rows through
`DeleteRunningRetainingSession`, which copies a nonempty running ID first. Terminal Resume with an
empty ID refuses (409) instead of starting a fresh conversation. The hook token is minted per
generation, so token binding is the generation condition. Bootstrap records live in a private
`chuck-term-*` temporary directory removed by the launching driver on every path.

In the authenticated SessionStart transaction, update both the current running native ID/TTY and
`sessions.last_session_id` when nonempty, conditional on the current token-bound running generation;
do not trust a generation supplied by the hook payload. Before matching-generation
teardown deletes running, preserve that current ID defensively; never overwrite a newer generation
or replace a known ID with empty. Legacy missing proof/ID stays recoverable as an explicit refusal,
not a fresh conversation. Bootstrap secrets live only in the one-use owner-only files/pipe, never
in running rows, driver IDs or process arguments; cleanup of those files is generation-owned.

**R55 — Retryable input commands retain authoritative acceptance and recovery.**
Extend existing input/attachment receipts to text as well as media; use one bounded annotation
command record with caller/source, command ID, canonical payload hash, exact target, source event
reference and effect/result references. States distinguish prepared/recorded, submitted, accepted,
definitely rejected and unknown consumption. Same key/hash returns the stored outcome; a changed
hash conflicts without mutation. Native submission uncertainty never becomes an automatically
deliverable held message. Room annotation command IDs remain the same authority, not another copy.
Migration 65 adds `attachment_receipts.assignment_task_id` (default empty): a prepared receipt
naming an open assignment is queued input that its continuation delivers (TS-10.R29). Startup
release skips it; claiming it for a turn clears the column in the same statement.
Migration 69 adds `attachment_receipts.source_agent_id` (default empty): a claim that moves the
receipt to the assignment's new owner records the accepting conversation in the same statement.
Replays to that conversation find the moved receipt; startup copies any of its attachments the new
owner lacks and keeps the accepting conversation's originals (TS-09.R69).
Migration 81 adds `attachment_receipts.claimed_task_id` (default empty): the claim copies the
assignment there, and the prompt snapshot keeps listing a still-`prepared` claimed receipt as
queued until its turn records the transcript message and marks it `submitted` (FS-03.R118).
Startup release still releases it for recovery.
Migration 83 adds `attachment_receipts.quota_chain_id` (default empty): quota observation binds
the interrupted prompt's exact receipts to the episode's recovery chain in its transaction
before publishing an uncertain delivery. Exclude those unknown receipts from recovery reads
and actions only while the matching agent and chain are scheduled, deferred or claimed. The
transaction that records that chain's confirmed continuation (or the exact continuation tuple's
success) marks only those still-`unknown`, undismissed, unclaimed receipts `submitted` and
publishes `input_recovery_changed` for each (FS-01.R42).

Command reservation, mail/task effects and receipt state use existing SQLite transactions where
they share this database. Canonical log append and native provider work are not falsely treated as
one SQL transaction: record stable identity before either effect, advance receipts after confirmed
boundaries, and reconcile a known canonical event/reference before retry. If the exact effect cannot
be proved, retain explicit uncertainty instead of another append or delivery. Keep authorized
canonical payload/result sizes within existing input limits and avoid retaining secret side data.
Receipts follow the owning conversation's existing retention/permanent-deletion lifecycle;
archival/reload does not erase the acceptance needed for harmless retry.

Input receipt transitions emit bounded structured diagnostics with agent/request identity,
operation, delivery state and fixed reason at queue acceptance/replacement, withdrawal, submission
and uncertainty. Input that continues a paused run also names its run, accepting visit and input
surface. Never log message bodies, attachment metadata/contents or raw provider errors.

**R56 — Offline repair publishes one complete conversation at a time.** For
FS-05.R43–R45, replace global reset followed by independently committed replay with one `sql.Tx`
per agent. The transaction reads that agent's prior retained fields before deletion, removes only
its `sessions`, writable `sessions_fts`, `tracked_files` and `tracked_commands` rows, replays its
canonical events, restores its retained fields and commits only a complete replacement. A nonempty
prior native ID wins over transcript metadata; prior effort and fast win even when empty/false.
If there was no prior session, use the canonical metadata rather than fabricated retained defaults.
Check that replay produced a session row and retained-field restoration affected that row; an empty
replay or a successful zero-row update cannot count as repair. Commit is the publication boundary.
Rollback or process interruption leaves that agent's old rows intact; earlier committed agents
remain repaired. An unsuccessful commit is never reported as success.

Reuse the live indexer's event, tracking, metadata, document-boundary and rollup logic (R16/INV §2),
with transaction-taking helpers or a narrow transaction-bound replay mode. Every replay SQL write
and read participates in the owning transaction, including metadata/flush operations and cwd lookup
for path normalization. Do not open nested transactions or escape to `sql.DB` while replay holds
the connection; the store has one connection. Unexpected query/scan errors must propagate rather
than silently changing tracked paths. Live incremental operations retain their existing transaction
ownership. Use fresh, per-agent replay buffers and release them on commit/rollback; do not retain a
second whole-history copy or move the retained authority into a process-wide rescue map.

**R57 — Source absence preserves existing repair state.** Discover the union of stored
session IDs and canonical source directories; check SQL iteration errors and close inventory rows
before opening a repair transaction. Failure to enumerate either inventory reliably stops repair
before replacement. An absent transcript root with stored sessions returns incomplete repair
without mutation, identifying the affected agents; an absent root with no stored sessions is a
successful empty no-op. A source directory's absence, a missing/unreadable log, or a log without
usable session metadata never authorizes pruning an existing session. Replay of a source-only agent
that cannot yield a session similarly fails without leaving partial rows.

Replay must actually read a readable canonical log through its complete-record prefix; a tolerant
reader's missing-file/empty success is insufficient. Use the existing transcript prefix/parser
seams, detect source unavailability at the read boundary and require decoded session metadata that
creates the replacement row. Preserve legacy metadata normalization, safe malformed/oversized-record
skips (R8), final partial-turn flushing and annotation boundaries; introduce no second parser or new
required legacy metadata fields. Repair uses R8's shared complete-record boundary.

Conversation-local source/metadata/replay-validation errors roll back that conversation's entire
replacement, report its agent identity and preserve all its old session, search and tracking rows;
continue repairing healthy neighbors. Database/capability/transaction errors stop further repair
with nonzero exit, rolling back the current transaction rather than disguising storage failure as
bad source. Earlier successful commits remain valid. Aggregate source failures separately from a
fatal stop; neither path reports full completion. Restoring the source and rerunning is harmless:
replace that conversation's projections without duplicating documents, file/command counts or
rollups. Repair creates no agent turn and does not mutate unrelated durable tables or source files.

**R58 — Preserve repair compatibility and prove the destructive boundary.** Keep
`index.Reindex(home, db) error`, the current `chuck reindex` command/home resolution and live-server
refusal. Its separate database writer remains an offline maintenance exception to R2, not an online
repair API or a stronger mutual-exclusion claim than the existing server guard. Keep the existing
SQLite journal/durability configuration, schema and transcript format. Detect `sessions_fts`
capability on the same transaction through the state-owned detector (R10). Full-text and plain
fallback objects are replaced using existing helpers; an unavailable FTS5 module skips only its
FTS deletion/writes while session/tracking repair proceeds under the existing metadata-search mode.
Never delete inaccessible FTS rows through a global reset. Real detector/SQL errors remain errors.

Return an error for incomplete repair, naming failed agent IDs and whether their prior data was
preserved or there was no prior snapshot; tell the operator to restore readable sources and rerun.
A fatal database error names the failing operation and agent when known without claiming that all
prior repairs rolled back. Only complete success prints `reindexed archive`; no new output format,
confirmation, CLI flag or UI is needed. FS-05.A26–A27 require a populated-store real-process kill
after destructive work but before commit, reopen/rerun and the existing native Resume consumer;
a mixed healthy/failed-source CLI case; and source-restoration retry. Add focused transaction
failure evidence for rollback, including a failure after replay before publication. Compare complete
prior rows/documents/tracking against independent fixture expectations, not only retained fields.
Reuse existing replay equivalence, annotation/partial-turn, tracking, FTS5/fallback and continuation
coverage; add no exhaustive phase/provider/build Cartesian matrix or live-provider requirement.

**R59 (implemented 2026-10-27) — The running background-task count is a live status column.** An additive
migration adds `status.background_running INTEGER NOT NULL DEFAULT 0`, read and written with the
other `statusColumns` by `ReadStatus`/`WriteStatus`. It is a live projection of the current
runtime generation, not history: the durable `background_task_state` transcript events stay the
record (R39's precedent of a live column beside durable events). `AgentState` projects it as
`background_running` (omitted when zero) only while the agent has a `running` row; a stopped,
crashed or archived agent projects zero whatever the stale column holds, so no cleanup write is
required on stop. Rollback leaves the column unread. *Verify:* migration and status round-trip
tests and a manager projection test for running, stopped and archived agents (FS-02.A64).

**R60 — Unrecorded annotation assignments reuse existing receipts.** For FS-13.R35
and TS-03.R75, reuse `annotation_receipts` and `CommitAnnotationMail`; no new table, transcript
event kind or persisted copy of the annotation payload is needed. An opted-out peer assignment
reserves the existing source/command identity and canonical hash, then atomically inserts target
mail, pending activation and accepted effect reference with `source_seq=0` (INV §9, INV §15).
Zero denotes intentional absence of a source event for this request, not an incomplete append;
derive that intent from the validated request/hash, never from zero alone. Do not call the
source-sequence transition or scan/repair a source event for an opted-out request. Accepted receipt
replay returns before revalidating a recipient that may since have stopped, without inserting mail
or repeating activation. A failed SQL transaction commits neither mail nor acceptance; the same
identity retries normally. Prepared opted-out commands recover through the same transaction after
restart without source-history reconciliation. Existing recorded/self paths retain their ordering
and uncertainty semantics. R55's receipt retention and deletion lifecycle and ordinary mail
retention remain unchanged; old source events are never removed. Verify rollback, restart and
lost-response replay against real durable receipts/mail/transcripts, plus old recorded receipts.

**R61 — retired 2026-10-30:** unshipped session-reset field/migration withdrawn; FS-01.R57
and TS-10.R62 reuse R45/R50's existing reset/due fields and reason vocabulary.

**R63 — Search provenance extends the existing SQLite projection.** For
FS-05.R48/R51–R52, retain `sessions_fts` and R16's metadata/turn/flush/close/legacy documents,
tokenizer, matching boundaries and authoritative transcript format. One forward-only migration
adds an ordinary derived `session_search_spans` table keyed by `(agent_id, document_id)`, with
`version`, `content_sha256` and `spans_json`. Version 1 stores
`{spans:[{start_byte,end_byte,seq,part_index,source_start_byte,source_end_byte}],
separators:[{start_byte,end_byte}]}`. Each ordered non-overlapping source span maps half-open UTF-8
byte offsets in the exact indexed `content` to `transcript.ProjectEvent`'s original text part;
source/document slice bytes must agree. Record trimming and inter-part/inter-event join
separators explicitly; separators have no invented source event. Store no additional conversation
text, tokens or second searchable index. Empty/metadata documents require no text-span row.

Extend the shared projection/document builder to produce text and provenance together; do not
duplicate the event-type switch or the FTS tokenizer. Live turn flush, explicit annotation flush,
generation-close flush and offline replay use that builder. Write/delete a document and its span
row in the same transaction, with a digest of the exact UTF-8 indexed text. Release both buffered
representations only after successful publication, retaining later-sequence events. Span lengths
and source offsets are validated and proportional to indexed parts. Admit at most 100,000 spans
and 8 MiB encoded provenance per document (including separators), enforcing bounds while collecting
and before decoding stored payloads rather than after unbounded accumulation. If this optional
mapping exceeds its budget, omit it while retaining the
complete searchable document; location resolution reports its bounded failure under TS-03.R83.
Neither a provenance budget nor a write failure silently truncates indexed text. R10's
unavailable-FTS path skips derived FTS/span writes together
while preserving authoritative state/rollups. Do not change FTS table shape or rebuild it at upgrade.

**R64 — Provenance has the existing repair and compatibility lifetime.**
Migration leaves all existing FTS documents intact and without guessed span rows. A missing span
row is a supported older-document state, not database corruption. TS-03.R83 may reconstruct
provenance transiently from a captured complete canonical transcript prefix through the selected
document boundary, using R63's pure builder without running `Reindex` or writing on the read path.
Accept only a reconstruction whose selected document bytes equal the stored content and digest;
for legacy documents require that equality too, never infer a sequence from `legacy` or a turn's
final event. On mismatch/unavailability, preserve the search hit and return location-unavailable.
Transient builders use R63's provenance bounds as well as TS-03.R83's read budget.

Include span rows in R56–R58's existing per-conversation repair transaction and rollback unit.
Successful offline reindex recreates them using the shared builder; failure or process interruption
preserves that conversation's prior text and span rows together. Session/document deletion removes
only associated provenance. Archival, Stop, Resume and backend switching retain it with the same
stable session identity. No new retention policy, automatic repair, external files or engine
dependency is introduced. Verify populated-store upgrade under both SQLite build variants,
live/replay equality, digest mismatch and interrupted reindex (FS-05.A29/A32; INV §2/§7/§9/§11/§16).

**R65 (implemented 2026-11-12; migration 74) — Fork points and snapshot resets extend existing records.** For TS-04.R110, a
turn-end journal event gains an optional `fork_point` object written once with the event; it is
never added to earlier events, search documents, exports or API payloads, and a clone's copied
turn-end events omit it because they belong to another native session. Absence means "no fork
point", so no backfill or migration of journals exists. For TS-04.R111, one migration widens
`quota_intents.reset_source` to accept `snapshot`; existing rows are unchanged and no column,
table or retention rule is added. Subscription quota observations stay in memory under
TS-04.R89. Verify the migration on a populated store under both SQLite build variants and that
an old journal replays with every fork action unavailable (INV §7/§9/§11).

**R66 (implemented 2026-11-24) — First-chat eligibility comes from fresh seeding.** For FS-04.R62–R64 and
TS-03.R87, write a first-chat eligibility flag with `config.json` only when both config and backend
catalog are absent before ordinary seeding. Persist the flag with the absent-only config write so a
partially completed seed can resume. A missing flag on upgrade, pre-existing catalog, or corrupt
config never qualifies. The flag is server-owned, adds no backfill or SQLite migration, and is
inactive once `onboarding_complete` is true. Setup persists the normal project/session records and
existing config and catalog settings. Use the existing catalog and config write authorities for
TS-03.R89's completion. A failed config write after catalog promotion retains the saved default
and the exact launched chat. Completion retry treats an already-promoted default as settled and
does not rewrite a newer default.

**R67 — The per-turn row records the turn.** For TS-01.R45–R47, one forward-only
migration extends `turn_budget`, the row every turn begin already writes and prunes to one per
agent. It adds the launch generation, a closed code-owned origin kind (`person`, `mail`, `task`,
`quota`, `room`, `owner_continuation`) with a nullable origin id, a state (`running` or `ended`),
the outcome the runtime resolved for the turn (TS-01.R42's values and the refused and unknown
results it maps to `error` today), and started and ended times. The helper that resets the turn
budget writes them in the same statement, so a begin adds no write and no transaction; the end
writes the outcome inside the existing turn-end status write.
Retention is unchanged: one row per agent, replaced at the next begin; the transcript remains
the history of turns. The budget counters, delivery key and inline-mail reservation keep their
meaning. A row written without a conversation-turn begin — the terminal hook's reset, the
implicit budget row, and every row that exists at migration — is `ended` with no origin,
generation or outcome, and TS-01.R46 and R47 read it as no row. No table is added and
`activations` is unchanged. An older binary refuses the newer schema through
the existing guard. *Why:* the only record that a turn is open is a flag in the runtime's
memory, so every other component infers it from `status` (INV §1, §20). *Verify:* a migration
test from a database holding a live budget row; a begin for each origin records it; exactly one
row per agent after any sequence of turns (INV §16).

**R68 — History scans read on their own connection.** Archive and project search,
reference scans and other read-only queries that scan retained history use a second, read-only
connection to the same write-ahead-log database, with a two-second busy timeout. Every write
and every read inside a write transaction stays on the single writer connection (TS-01.R10).
The runtime captures the executing turn's quota-continuation flag with each control
observation. Progress on other turns bypasses the quota lookup. The durable quota claim still
authorizes receipt writes for the exact generation and turn. Manager Touch serializes
recompute and publication with hook and stale-correction mutations. *Why:* with one pooled
connection a project search held every other store call for 260–400 ms on a 49 MB database, and
a point read that takes 8 µs waited 37 ms on average. *Verify:* a point read during continuous
search stays within a small multiple of its idle time; the store's write paths still open no
second writer. Check the separation by holding the history connection for the entire point
read and write, then verify that the history handle rejects writes.

**R69 (implemented 2026-11-20) — Edit retains an immutable history and one recoverable commit decision.**
For FS-01.R61 and TS-01.R51, store the edit in one `edit_transitions` record keyed by
agent/request id. *As built 2026-11-20:* that record owns the replacement text and original
attachment descriptors until dispatch, when it hands them to an ordinary input receipt under the
same request id; after that only the receipt decides delivery. Store the payload hash,
expected active revision and source message, superseded sequence range, old and candidate native
session selections, launch generation, phase, boundary-event identity, dispatch-started flag,
an aborted edit's recovery acknowledgement (migration 82; earlier aborts read as acknowledged)
and bounded result. Transition metadata is at most 8 KiB and never copies transcript content.
Allow one nonterminal edit or committed undispatched replacement per agent.
Phases are preparing, committing, committed and aborted;
committed input retains the ordinary receipt's independent delivery state. Retain records and
superseded transcript bytes for the conversation's existing lifetime, deleting them with it.
Use a forward-only additive migration, defaulting existing conversations to revision zero.

Preparation persists acceptance before provider preparation. A single SQLite transaction records
the irreversible committing decision and its candidate selection, after candidate proof and
start readiness. A synced, idempotent journal event conversation_revision then records
{request_id, revision, replaces_from_seq, replaces_through_seq}. Its identity is allocated once,
with uncertain writes handled under R52. Finish the session snapshot and committed phase in a
SQLite transaction before publishing or dispatching input. Ordinary history/session reads and
all admission paths reconcile or report editing while the decision is incomplete, so a reader
cannot pair the new history with the old provider selection. Startup examines every nonterminal
record before ordinary reconciliation: abort preparing, complete committing from its recorded
decision, and restore committed delivery from its receipt. Never infer an abort from a lost
HTTP connection. Repeated recovery detects an already-complete boundary by request id and never
appends another or reuses sequences. A missing or uncertain boundary holds admission with an
actionable history error until ordinary journal repair proves its outcome.
Before entering ordinary prompt admission, durably mark dispatch started in the same SQLite
transaction that creates the ordinary receipt, so the replacement always has exactly one recovery
owner: the undispatched edit before that transaction, the receipt after it. Recovery may submit a
known undispatched replacement once, under the same receipt and reservation. Once dispatch
started, the ordinary receipt determines submitted, released, failed or unknown; a surviving
prepared receipt is unknown and cannot be automatically resent.
Recovery preserves the edit action: an aborted precommit edit hands its text to a newly
validated edit successor, acknowledging the old receipt only after that successor accepts.
After commit, recovery hands replacement input to the already-revised conversation and never
creates another revision of the superseded source message. Unknown delivery keeps the existing
explicit-recovery acknowledgement and warning.

**R70 (implemented 2026-11-20) — Active history is a shared projection of retained revisions.** The journal
keeps original bytes and monotonically increasing sequence ids. A conversation_revision hides
the selected user message and its turn's events through the captured source tail from the
active view, while keeping revision metadata and unrelated durable control/audit records.
An event's historical identity, attachment ownership and generation are never rewritten.
Implement one revision fold in internal/transcript for the ordinary read, bounded context,
primer, clone-prefix and reindex paths; live projections consume the same committed boundaries.
Apply all relevant revision boundaries before a since-seq or page filter, including on a
reader that begins after the boundary it needs. Existing logs without revisions retain today's
meaning. Explicit immutable source references continue to resolve their exact retained bytes
under the existing authorization, while ordinary search and unpinned context use active history.
Capture a consistent journal prefix and active revision for each read; an edit committed after
that snapshot is a subsequent revision, rather than a mixed page. Hydration keeps the existing
atomic snapshot/subscription ordering and applies any later invalidation.
New excerpts bind to the revised active document digest; old search hits fail their existing
digest check rather than silently moving.

For FS-03.R50/R100, a Steer writes a synced `user_text` with `steer_pending` before
calling the provider. A synced `steer_resolution` settles that exact prompt sequence.
Acceptance confirms the original row. Explicit refusal or a no-consumption fallback
removes its content from active history while preserving sequence continuity. Unknown
delivery or a missing settlement leaves the original row visibly unconfirmed. Active
search indexes the prompt only on confirmation. Clone prefixes omit settlement records
because their target sequences belong to the source.

Search text, span provenance, previews and rollups rebuild together from active history through
the existing per-conversation repair/index builder. A committed revision whose index repair
fails marks that conversation's search projection unavailable until repaired; stale text is
never returned as current. *As built 2026-11-20:* the failure withdraws the conversation's
full-text rows and span provenance, keeps its session row, and records the edit's reason naming
`chuck reindex` as the repair. Journal truth remains committed. Reset live accumulators before
indexing the replacement turn. The revision event is metadata, carries no native ids or message
text, and never settles quota, task, room, mail or turn control. Retained audit records do not
re-trigger any of those effects. Verify populated-store upgrades under both SQLite variants,
repeat edits, suffix pagination, restart and failed reindex (FS-01.A43; INV §2/§7/§9/§11/§15/§17).

**R71 (implemented 2026-12-02) — Question records omit secrets; pending questions are process-lifetime.** For
FS-03.R127–R129, `question_request` and `question_resolved` are ordinary journal events. They are
indexed for search with secret answers excluded. Redaction happens before the append, so a secret
value never reaches the journal, full-text index, export or log. Pending questions, their timers
and held peer requests live only in runtime memory, as R49 holds approvals. Restart restores no
waiter, and the reader folds an unresolved historical request as **Cancelled**. The record and
the peer answer follow the permission ordering: emit the resolution, then answer the peer. A
failed append still answers the peer with the person's choice, because withholding it would
leave the agent paused with no legal move. The failure is reported through TS-03.R73's
non-transcript surface, and the journal then shows the question as **Cancelled** even though the
agent received the answer (INV §15/§18/§22).

**R72 (implemented 2026-12-09) — Turn cursors and the rewinding edit phase are additive records.** For
TS-04.R126–R128, store at most one cursor per root turn, keyed by agent and the turn's
transcript sequence. Store the opaque cursor id (at most 256 bytes), fork/rewind flags and
native session id, and never transcript content. Replacing a turn's cursor is an
idempotent upsert of the latest one. A cursor whose turn lies in a superseded revision range is
retained but never selected. Delete cursors with the conversation. Extend R69's edit phases with
`rewinding` between preparing and committing and record the sent cursor in the transition.
Recovery resolves `rewinding` only through TS-04.R127's read-back, never by inferring an abort or
commit. *As built:* migration 85 adds `turn_cursors` keyed by agent and the turn's person-message
sequence, which the turn's transcript `turn_end` record also carries as `turn_start_seq`, and
copies `edit_transitions` into a definition whose phase check admits `rewinding`, with
`rewind_cursor`. Entering `rewinding` also records the superseded range, so read-back commits
the range the edit validated.
For a rewind edit the old and candidate native session selections are equal. Use a
forward-only additive migration: existing turns have no cursor, and existing records keep
their phases.

**R73 (planned) — Chat follow-ups extend the attachment receipt lifecycle.** Keep one durable
receipt for each accepted Send. Associate pending chat receipts with the admitting runtime
generation, an immutable queue entry ID and order, and a revision of the deliverable text and
attachment references. Extend the existing receipt store additively, with existing records continuing
through their current startup and recovery paths. Assignment receipts retain their own owner and
queries. Enumerate chat queue entries in acceptance order with a bound of five per conversation.

At admission, store immutable original-request evidence beside the original request ID and
fingerprint. That evidence holds the action, recovery source, text and ordered attachment
selectors. Each selector holds the submitted attachment ID and the descriptor metadata covered
by the fingerprint, never bytes. Edits change only the deliverable revision. Replay validation
reads only this evidence and so does not depend on the current revision or retained files.
Original evidence grants no ownership. For revised queue entries, startup uses the original
selectors to identify superseded uploads (FS-22.A12). Prune those copies even after their
pending markers have cleared only when no current receipt or transcript event references
them. If enumeration fails, preserve the conversation's copies under R47. Older receipts
without the evidence keep their current replay path.

For a draft-tracked Send (TS-03.R99), exact status uses original-request admission evidence
from this same receipt. Preserve the admission fact across delivery settlement, edit, queue
release, recovery and restart. When an identifiable draft-tracked request is definitively
refused before admission, record an exact-request refusal in the receipt store. Admission and
refusal are mutually exclusive terminal decisions for that request ID. An exact retry of a
refused ID remains refused. Retain the decision with the original-request replay evidence.
Absence of a receipt or an unreadable receipt establishes neither decision. Refusal evidence
owns no queue entry or attachments and does not change turn or quota state.

Admission checks the bound and makes the full receipt pending in one transaction. Edit, withdrawal
and delivery claim compare the expected identity and applicable revision against the current
pending entry. Save atomically records the revised payload, request identity for replay of that
revision and references to staged new uploads. Keep referenced files through the existing
attachment lifecycle. On refusal discard provisional uploads via the established cleanup path.
Increment the revision, retaining the same entry identity and order. Browser replies and stream
events never change durable ownership. Only the exact handoff acknowledgement below can do so.
The reserved receipt remains tied to its exact claim until a definite Steer refusal returns it to
pending, or until it settles through the normal input-delivery path.

Delivery adds two values before `submitted`. `claimed` means the exact claim exists, the turn is
admitted and no byte has been written to the provider. `writing` is committed by the transport's
pre-write hook. That happens after the `prompt_written` marker is appended and synced, and
immediately before the first byte. `writing` therefore proves to every reader that the marker
committed and that a frame may be partial or complete. The receipt is the single authority for
delivery state, transcript visibility and search visibility. A marker line, synced or not, never
makes an event visible by itself. The receipt gains these additive fields:
- `index_pending`, set in the claim commit. Only successful indexing after the `writing`
  commit or successful startup reconciliation clears it.
- a release reason. `unsent` marks a release before the `writing` commit, including a transport
  refusal before any write.

The canonical user event is stored as pending-write. It is visible only while the receipt is
`writing`, `submitted` or `unknown`. A `claimed` or `released` (`unsent`) receipt hides it, even
when its marker line survives on disk. Startup then appends `prompt_unsent` and removes any
index entry (TS-01.R54). Live indexing and rebuilds exclude pending-write text from search
documents until the receipt proves the marker committed. Search also checks the exact receipt
when resolving the prompt as a result or excerpt. Settlement to `submitted` or `unknown` follows the
TS-01.R54 classifier and boundary. Each transition compares the exact claim, so late callbacks
cannot move another claim. Repairs are idempotent by request ID. Existing `submitted` receipts and
user events without a delivery field remain visible as before.

A pending chat receipt gains an additive `manual_admission_request_id`. It records the first
accepted Send now or Send that requested manual admission while that receipt was the head. Later
requests coalesce onto it. Each Send now request ID gets an additive admission row naming the
head receipt, written in the same transaction and retained with that receipt, so its replay finds
the head after the field clears. A Send keeps its own receipt. It is set only in the `RequestQuotaManualAdmission` transaction and cleared by the
transaction that claims the receipt. It lives on the queue entry rather than the quota episode,
so it survives `observeQuotaTx` replacing the episode and resetting its token. It is released
with the entry on teardown and at startup. TS-01.R54 owns its precedence and consumption.

Release never-submitted entries individually on teardown and release orphaned pending entries
during startup. Startup releases `claimed` receipts as unsent through the same repair, settles
`writing` receipts `unknown` and reconciles every `index_pending` receipt. Visit pending
receipts in pages of at most 1,000 in stable row order. Advance past a failed conversation
repair and retain its pending flags for the next startup. Keep released, failed
and uncertain receipts available by exact request ID, with bounded pages for discovery.
Index active queue entries in acceptance order and offered recoveries in receipt row order
without scanning retained submissions. An older recovery page seeks below its cursor.
A new
accepted recovery attempt settles only its
source receipt.

A text withdrawal that requests draft handoff moves the entry to `withdrawing`. The move records a
server-minted handoff token and a two-minute lease in the same compare-and-set. A `withdrawing`
receipt is excluded from recovery discovery, recovery claims, dismissal and status `offered`.
Each withdrawal has its own receipt, token and lease, so overlapping withdrawals in one
conversation never share or replace ownership.
Acknowledgement with the exact token settles it as dismissed and records that token as the
settler. A retry with the same token then replays success. Any other token, or an acknowledgement
after expiry, is refused. An explicit release with the token returns the receipt to `released`.
The server's live expiry routine visits only due leases through a partial deadline index,
in batches of at most 100. The timer and prompt recovery reads and mutations run that same
routine. Each committed expiry publishes `input_recovery_changed` for its conversation and
request so attached devices refresh recovery. Startup releases abandoned handoffs before
clients can attach.
Withdrawal without draft handoff, and every attachment-bearing withdrawal, releases directly as
before (FS-03.R90/R133, INV §§5/19).

**R74 (implemented 2026-12-30) — Card facts are recorded where their transitions commit.** Migration
117 adds `status.state_since` (epoch milliseconds, 0 when unknown) and `agent_replies`
(`agent_id` primary key, `replied_at`, `opened_at`). Every status upsert sets `state_since` only
when the state value changes. Ending a turn with outcome `completed` writes `replied_at` in the
same statement group that ends it. Opening a chat raises `opened_at` and never lowers it. Upgraded
rows start with an unknown time and no reply record. The last user message is not copied into SQLite;
it is read from the transcript with message recency (TS-08.R118).

## 3. Interfaces & data shapes

**R45 (implemented 2026-10-11) — Quota recovery is one bounded record per conversation.** For
FS-01.R40–R45/TS-10.R39–R44, one forward-only migration adds a state-owned quota-recovery row
keyed uniquely by `agent_id`, plus an indexed nullable UTC due time for dispatch. It holds only
the current episode id/revision, source runtime generation/executing turn, a validated closed
source-owner descriptor, observed/reset/due instants, continuation state/attempt token and
provider-start/notice receipts. Owner references identify existing work; they do not copy its
instruction, transcript, result, staged room submission or authority. Bound the owner descriptor
to 1 KiB and store only declared reason codes, never raw provider/account/credential data.
States distinguish disabled/unknown-reset, scheduled/deferred, claimed, continued, cancelled and
needs-attention. At most one pending source activation is associated with the current episode;
replacement, cancellation and receipt writes compare that episode/revision in one transaction.
Retain the one current record until conversation deletion; normal agent deletion removes it and
its pending activation. A newer episode replaces the current record without rewriting transcript
history. Replacement atomically moves any outstanding notice to an attempt-keyed receipt
containing only the agent, episode, attempt, generation, turn and notice key. The index transaction
consumes that receipt with the session counter update. Agent deletion removes any remaining
receipts. Startup preserves the current episode's exact unfinished owner before generic
task/run/room recovery.

Version-1 `config.json` adds optional boolean `auto_continue`, with omission resolving true and
explicit false preserved for fresh and existing installations. It is live server policy, never
frozen into role/session launch configuration. Notice payloads may carry a bounded Chuck-origin
continuation-attempt key (at most 128 runes) for idempotent append/recovery under TS-10.R44;
the exact visible sentence is FS-01.R45's. Notice retention/search behavior stays TS-04.R80's.
Use the existing atomic owner-only config writer, sole SQLite writer and ordered transcript
writer; add no second database, quota-history log, generic schedule table or raw provider cache.

Implementation checkpoint (2026-10-11): configuration default/persistence is covered by
`internal/config/appconfig_test.go`; the single-row migration is in `internal/state/schema.go`, and
state/CAS operations are in `internal/state/quota.go`, `quota_admission.go`, `quota_controls.go`,
`quota_owners.go`, `quota_projection.go`, `quota_notices.go`, and `quota_success.go`. Restart,
deletion, ownership, boundedness and receipt regressions are in `internal/state/quota_test.go`,
`quota_controls_test.go`, `quota_room_test.go`, and `quota_notices_test.go`. Server settlement and
policy integration are in `internal/server/quota.go`, `quota_controls.go`, `quota_dispatch.go`,
`quota_notice.go`, and `internal/server/config_handlers.go`. Reset and due
timestamps remain nullable; the current provider paths do not supply a verified reset time, so these
records expose `unknown_reset` instead of a provider-driven scheduled state.

The durable layout is:

```text
$CHUCK_HOME/
  config.json
  backends.json
  config-sources.json
  layout.json
  roles/{id}.json
  projects/{id}.json
  pipelines/{id}.json         reusable pipeline templates
  project-resources/{id}/     opaque agent/person shared material; never indexed or scanned
  codex/                      private Codex runtime profile; sessions/history remain here
  cache/codex-profile.json    managed setup-mirror manifest; never contains credentials
  state.db
  sessions/{agent_id}/transcript.ndjson
  cache/config-sources/**
```

The binding schemas for roles, projects, backends, and global config are defined by FS-04 and
FS-09. Federation binding/effective-view shapes are defined by TS-07. SQLite table definitions and
migration order live in `internal/state/schema.go` and execute through `migrate.go`; that executable schema is subordinate to
R1–R26 and must be reflected here when its contract changes.

## 4. Invariants

- **INV §3:** durable fields needed after restart are persisted at the mutation boundary, not
  reconstructed from mutable config.
- **INV §5:** every authoritative in-memory accumulator has a restart seeding path.
- **INV §7:** stream and SQL readers handle empty, truncated, oversized, and mid-iteration failure.
- **INV §10:** caches and indexes declare their authority and refresh boundary.
- **R12 — Migration/spec lockstep.** A migration that changes a durable shape or compatibility
  promise must update this spec (and the owning FS/API spec) in the same completed change.
- **INV §2:** launch, resume, and switch use the same project-resource composition helper rather
  than independently rebuilding the environment, prompt, or additional directories.

## 5. Deviations & open decisions

- **Offline reindex preservation implemented 2026-10-22 (R56–R58).** The approved partial-repair
  policy uses per-agent atomic replay within the existing database, without a schema migration.
  `TestReindexKilledBeforePublication` proves real-process interruption/reopen/retry;
  `TestReindexPreservesCompleteFailedProjection` and `TestReindexStorageFailureBeforePublication`
  prove complete failed-projection preservation and fatal storage rollback. The CLI partial-repair
  test and server Resume wire test cover operator results and native continuation. CR-A1-1/2
  await independent review; CR-A1-3 remains separately owned.

- **Journal outcomes shipped 2026-10-20 (ASW-1, R52):** health lives in its own `conversation_health` table
  (migration 57) rather than `sessions` columns, because the open-writer marker must be recordable
  before a new agent's `sessions` row exists. A surviving open marker always yields one
  "may be incomplete" gap notice: unsynced streaming output cannot be detected after a crash.
  Index degradation is tracked in memory and logged; its repair remains the offline `chuck
  reindex`, not an automatic projection retry.

- R46–R47 were approved 2026-10-12 and implemented 2026-10-13. Migration 51's checkpoint-50
  upgrade and attachment receipt restart/recovery behavior are covered by `internal/state` receipt
  tests and server/runtime attachment tests. Provider consumption remains distinct from host
  acceptance; a crash after dispatch may leave an unknown delivery outcome, which cannot be retried
  automatically. Legacy text-only holds retain their existing process-local lifetime.

- **Pipeline replacement:** TS-09.R37/R40/R45 and TS-10.R25/R27–R33 define the forward-only schema
  update and authorized legacy reset that replace R17's old pipeline rows, R26's creator projection,
  and extend R25's task storage when shipped. Source selectors in R24 retain canonical context
  identity through TS-09.R48; old report references become tombstones rather than being rebound.
  Task outputs, retained lineage and wait intents are state-owned records, not transcript-derived
  reconstructions. The legacy reset removes no unrelated configuration, tasks or transcripts.

- Turn-document indexing deliberately cannot satisfy a query whose terms occur only in
  different documents. That product limitation is specified by FS-05.R25–R27 and tracked for
  evidence-based reconsideration in `ideas.md`; it does not change raw transcript authority.
- Hook-only file/command activity does not consistently advance session recency. FS-05 records the
  user-visible consequence as an open gap.
- Startup does not recursively repair permissions on an existing home tree, and role/project reads
  do not reject valid-name symlink files. Both are recorded hardening gaps in
  [`ideas.md`](../../ideas.md).

## 6. Traceability

- Config: `internal/config/atomic.go`, `appconfig.go`, `appconfig_test.go`, `seed.go`, `validate.go`,
  `types.go`.
- Project resources: `internal/config` path/layout helpers; project CRUD and lifecycle
  composers in `internal/server`.
- Codex isolated profile: `internal/config` profile-refresh helper; child-env composition in
  `internal/server/{launch,resume,switch}.go`; process spawn in `internal/runtime/chat.go`.
- Schema/migrations: `internal/state/migrate.go`, `schema.go`, `state.go`, `running.go`, `session.go`.
- Archive persistence and compensation: `internal/state/agents.go`
  (`SetAgentsArchived`, `RestoreAgentArchiveStates`), `internal/server/archive_actions.go`.
- Transcript: `internal/transcript/writer.go`, `reader.go`; runtime append in
  `internal/runtime/chat.go`.
- Index/archive: `internal/index/indexer.go`, `reindex.go`, `internal/archive/archive.go`.
- Context reference persistence (R24): forward-only tables and typed state methods in
  `internal/state`, consumed through `internal/contextref`; canonicalization, cascade, tombstone,
  grant, and personal-preference regressions named by FS-15.A1–A5/A7.
- Pipeline supervision read index (R26): task migration/query-plan regressions named by
  FS-14.A17/A23 and TS-09.R28.
- Proposal decline/delete claims (R29): migration 22 in `internal/state/schema.go`,
  `DeclinePipelineProposal`/`DeletePipelineProposal`/`ListPipelineProposals` in
  `internal/state/pipelines.go`, the claim-loss sentinels in `internal/state/errors.go`, and
  `internal/state/pipeline_proposals_test.go`.
- Worktree ownership (R27): migration 20 in `internal/state/schema.go`, typed methods in
  `internal/state/worktrees.go`, path rules in `internal/config/worktrees.go`; regressions in
  `internal/state/worktrees_test.go` and `internal/config/worktrees_test.go`.
- Regression anchors: `TestHomeTreeIsOwnerOnly`, `TestStateDBIsOwnerOnly`,
  `TestTranscriptIsOwnerOnly`, `TestReindexPreservesFinalPartialTurn`,
  `TestEmptyArchiveMarshalsResultsArray`, `TestSearchFallbackFiltersMetadata`,
  `TestArchiveProjectReportsCompensationFailureAndPublishesDurableFallback`.
- Planned agent-knowledge cache ownership and atomic projection: TS-11.R1–R3.
