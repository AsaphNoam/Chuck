# FS-04 — Configuration & Onboarding

**Status:** Partial
**Code:** `internal/config/`, `internal/server/config_handlers.go`, `internal/server/directory_picker.go`, `ui/src/features/settings/`, `ui/src/features/onboarding/` · **Journeys:** J2, J9
**Absorbed:** [`phase-3-config-onboarding.md`](../../archive/phases/phase-3-config-onboarding.md)

## 1. Purpose

Chuck is configured by small, hand-editable JSON files under `~/.chuck/` (or
`$CHUCK_HOME`): `roles/{role}.json`, `projects/{project}.json`, `backends.json`, `config.json`,
`layout.json`. This spec governs the Settings UI and REST surface that edit those files as a
convenience over the same on-disk shapes, plus the first-run onboarding wizard that gates the
dashboard until a minimum viable configuration exists. Direct JSON editing stays valid at all times;
the UI never becomes the sole writer of config. Backend/model catalog detail and credential-check
semantics live in **FS-09**; Claude/Codex configuration federation lives in **FS-08**.

## 2. Behavior

### 2.1 Roles

- **R1.** A role is `{title, system_prompt, skip_permissions}`. `skip_permissions` is tri-state:
  `null` = inherit the global `config.json` `skip_permissions`; `true` = always skip; `false` =
  always prompt. The API and UI preserve the null/true/false distinction (never coerce null to
  false).
- **R2.** `GET /api/roles` lists roles; `POST /api/roles` creates one; `PUT /api/roles/{role}`
  replaces one; `DELETE /api/roles/{role}` removes one. The Settings → Roles tab drives all four.
- **R3.** A role id is a slug matching `^[a-z0-9][a-z0-9-]{0,62}$`. The id is fixed at creation and
  cannot be renamed through the UI or a `PUT` (a `PUT` body id, if present, must equal the path id).
- **R4.** `title` is required and ≤ 120 characters; `system_prompt` may be empty. The role-edit form
  states that "editing a role affects future launches only."

### 2.2 Projects

- **R5.** A project is `{title, color, cwd, add_dirs, context_prompt}`. `color` is an RGB triple of
  integers 0–255 (display accent; first-party selection is constrained to the six presets in R39);
  `cwd` is the working directory (a leading `~` is expanded at
  launch); `add_dirs` is a list of extra accessible directories; `context_prompt` is injected into
  every agent launched in the project.
- **R6.** `GET/POST /api/projects`, `PUT /api/projects/{project}`, `DELETE /api/projects/{project}`
  mirror the role CRUD surface, driven by the Settings → Projects tab. Project ids follow the same
  slug rule and immutability as role ids (R3). Unlike roles, a project id is normally **not** typed
  by the user — it is server-derived from the title (R31).
- **R31.** On `POST /api/projects` without a `project` id (empty or absent), the server derives one
  as `slug(title)-<timestamp>`: `slug(title)` lowercases the title and collapses every run of
  non-`[a-z0-9]` characters to a single hyphen (leading/trailing hyphens trimmed, base truncated so
  the whole id satisfies R3), and `<timestamp>` is the local creation time formatted
  `YYYYMMDDThhmmssZ` lowercased — e.g. title `Chuck Demo` → `chuck-demo-20260714t202825z`.
  An explicitly supplied, valid `project` id is still honored and validated (R6), so API/CLI callers
  keep full control. The Settings and onboarding project forms no longer expose an id field; they
  always rely on server derivation. A derived id is immutable exactly like a supplied one (R3).
- **R7.** `title` is required (≤ 120), `cwd` is required, and each color channel must be 0–255. A
  `cwd` that does not exist on disk is a **non-blocking warning** (`cwd_not_found`), returned
  alongside a successful save — not a validation error. A `POST /api/projects` body with
  `require_cwd: true` instead refuses a missing, non-directory or relative `cwd` with a `400`
  `cwd_unusable` field error before writing anything; the first-chat form sends it (R64).
- **R35.** A project additionally has an `archived` boolean, defaulting to `false` when
  absent from a newly created or existing hand-edited project file. Setting it to `true` preserves
  the project's immutable id, workspace configuration, resources, and every agent/session record;
  it moves the project and all of its agents together between the active and archived dashboard
  collections (FS-02.R29/R33). An active project can also have individually archived agents, in
  which case it remains in the active dashboard and appears in Archive as their parent.
  An archived project cannot host a running or newly launched agent; it must be reactivated before
  any of its agents can be restored or resumed.
  The project CRUD response and Settings surface expose the field, and either state can be changed
  without re-creating the project.
- **R36.** An archived project is ineligible wherever a project is selected for a new
  process. A stored `default_project` may continue to name an archived project as a dormant
  preference, but the New Agent modal, onboarding Launch step, pipeline run setup, and Chucky
  builder list only configured active projects and preselect the default only when it is active.
  Direct JSON edits that archive the default therefore do not create a launch trap; restoring that
  project makes the preference eligible again without rewriting `config.json`. `project.done` in
  R21 requires at least one configured active project. An explicit API/CLI submission naming an
  archived project is rejected under TS-03.R20.
- **R39** — First-party project color selection is constrained to a fixed palette of six
  predetermined accents (the canonical set and values are defined once in TS-08.R37). Each preset is
  stored and transported as its RGB triple exactly as R5/R7 define, so the persisted shape,
  `/api/projects` payloads, and channel validation (R7) are unchanged and any historically stored
  triple stays valid. Every first-party color entry point — the Settings → Projects form, the
  onboarding project step, and the dashboard project context menu (FS-02.R39) — offers only these six
  presets as selectable swatches rather than free-form channel inputs, and a newly created project
  defaults to the palette's first accent. The API continues to accept any in-range triple from
  non-UI callers; no server-side enum enforcement is added, preserving compatibility.
- **R42** — Every first-party project form that asks for a user-selected project
  directory provides a **Browse** action: Settings create/edit covers both the primary `cwd` and
  each new `add_dirs` entry, while onboarding covers its primary `cwd`. Browse opens the standard
  macOS folder picker and appears only when Chuck runs on a Mac; on Ubuntu the same path fields
  stay editable without it (FS-10.R32). Choosing a directory replaces
  `cwd` or fills the pending additional-directory entry with that directory's absolute path;
  confirming the project form or explicitly adding the pending additional directory remains the
  only operation that changes the form, and confirming the project form remains the only operation
  that saves project configuration. Canceling the picker, closing it, or a browse failure leaves
  the current field values and project configuration unchanged. Path fields remain directly
  editable, including support for the existing leading `~` form, so browsing is a convenience
  rather than a new requirement or storage format. Confirming the form while a pending
  additional directory is typed but not added refuses the save with an inline reason, so the
  entry is neither silently dropped nor added implicitly.

- **R45.** A project additionally has an optional `base_branch` and an optional
  `setup_command`, both absent by default; existing project files without them stay valid and read
  as empty. Both round-trip through the project CRUD surface (R6) and the Settings → Projects form
  like every other field. `base_branch` names the branch new independent work derives from in
  FS-19.R2; empty means the repository's default branch is auto-detected at use time.
  `setup_command` is the non-interactive bootstrap Chuck itself runs inside a freshly created
  or recreated checkout (FS-19.R3/R7); it never runs at agent launch, so R13's composition timing
  is unchanged.

### 2.3 Backends & models editing surface

- **R8.** The Settings → Backends tab edits the whole `backends.json` document and saves it with a
  single `PUT /api/backends`. It adds/removes backends, adds/removes models, edits backend-level and
  per-model env pairs, and picks exactly one default backend (radio) and one default model per
  backend (radio). Backend environments and per-model Environment overrides under Model settings
  use the same row editor. Adding a row or clearing its name preserves its draft value and focus.
  Sensitive env values (keys matching `KEY|TOKEN|SECRET`) render masked with a per-row reveal
  toggle. Removing a row cannot reveal another value. Duplicate trimmed names block saving within
  one environment. A model can override a matching backend variable (FS-09.R4).
- **R9.** Saving normalizes the document (auto-promoting a sole default where one is missing) and
  returns per-backend credential results. The catalog shape, validation invariants, credential-check
  semantics, and per-backend capabilities are specified in **FS-09**; this spec only asserts that the
  Settings UI is the editing front-end to that surface.
- **R40** — **Add backend** opens an application dialog rather than inserting an
  incomplete card into the Settings document. The person chooses the provider type first; Chuck
  supplies a matching editable display-name suggestion and a usable provider starter model, so a
  selected **Codex** type never begins with a confusing **Claude** identity or an invalid empty
  model. Submit uses TS-03.R23's item-scoped create operation: the server builds the starter from the
  same provider template as fresh-home seeding and adds exactly that valid backend to the durable
  catalog without submitting, saving, replacing, or discarding unrelated whole-catalog Settings
  drafts. If the catalog was empty the new backend becomes its default; otherwise the existing
  default is preserved. If another catalog mutation commits after the Settings draft loaded, its
  later complete save is rejected and leaves that draft intact for reload/reconciliation rather than
  silently deleting the newer backend.

  Claude/Codex creation also offers **Create and use my configuration**. It durably creates the
  backend, then performs FS-08.R34's normal project-free Linked connection as the same visible
  action. Validation or the initial backend write failing leaves the catalog unchanged and keeps the
  dialog open with an actionable error. If backend creation succeeds but native connection fails,
  the valid backend remains saved and unbound, the dialog shows the specific retry action, and no
  state claims it connected. Cancel or Escape before submission changes nothing; after a backend is
  saved, closing the dialog never deletes it. The new card is merged into the editor while every
  unrelated unsaved edit remains intact. Existing backend editing stays on the complete-document
  Settings save; this change does not create a separate management screen or alter a running agent's
  frozen runtime.

### 2.4 Layout & global config

- **R58 — Desktop default-persona toggle.** Settings → Roles offers a
  **Default persona** checkbox for each visible persona. At most one is checked, reflecting
  the saved `default_role`; selecting another replaces that preference through the existing
  partial configuration update. Clearing the checked persona saves the canonical internal
  `default` role, so no checked persona means No persona for ordinary new launches. Existing
  agents and explicit launch/automation choices remain unchanged. Show a short explanation of
  that fallback, saving feedback and read/save errors; disable controls until configuration is
  loaded and while saving. Failed writes retain the saved selection and permit retry. If the
  canonical empty role is unavailable, explain that it must be restored before clearing the
  selected persona; never silently substitute customized `default` content for No persona.

- **R10.** `config.json` holds `default_project`, `default_role`, the global `skip_permissions`
  boolean, `notifications`, and non-user-editable `version`/`port`. `GET /api/config` returns the
  config plus a computed `onboarding` block (§3); `PUT /api/config` is a partial merge of the
  user-editable subset. Within `notifications`, merge the supplied desktop setting and each
  supplied mute key into the saved preferences. A control writes only its own preference.
  Notifications withholds editing until preferences load and offers Retry when the read fails.
- **R11.** `PUT /api/config` rejects `version` and `port` with `400 immutable`. A non-empty
  `default_project`/`default_role` must reference an existing project/role, else `400 not_found`;
  this keeps the New Agent modal and onboarding from pre-selecting a dangling default.
- **R12.** `layout.json` (card order, density, group collapse) is owned by FS-02; this spec only
  notes it is one of the seeded config files (R14) governed by the same JSON-file model.
- **R46** — The user-editable global configuration adds an optional
  `message_budget_per_turn` integer, joining R10's fields, owned by FS-06.R28. `GET /api/config`
  returns it and `PUT /api/config` merges it under R11's existing rules; an absent, non-numeric,
  zero, or negative value means the default. No Settings control is added for it in this change: it
  is edited in `config.json` or through the configuration API. The value changes messaging behavior only and alters no launch
  snapshot, project, agent, pipeline, role, or onboarding readiness.

- **R38** — The user-editable global configuration adds an optional
  `appearance_skin` preference owned by FS-12. The Settings → Appearance control reads and writes it
  through the existing configuration surface. Supported values are the unskinned Core and installed
  built-in skin ids; absence means Core. The preference affects presentation only and does not alter
  launch snapshots, projects, agents, pipelines, or onboarding readiness.

### 2.5 Composition timing

- **R53 (implemented 2026-10-11)** — Settings expose one global **Auto continue after quota reset** toggle,
  enabled by default on fresh and existing installations when absent; explicit false is preserved.
  It reads/writes through the existing global configuration API and survives restart. Its help says
  that Chuck automatically continues quota-interrupted chats at the provider's known reset time,
  including task/pipeline/Think Tank agents, and continued turns use the provider normally.
  A change applies immediately under FS-01.R43, rather than only to new launches under R13;
  an applying/failed save reports the actual saved state and a readable error. It changes no
  permissions or onboarding gate and adds no per-agent override.

- **R59 (implemented 2026-10-17; direction confirmed 2026-10-16)** — R53's existing Auto continue setting also
  controls FS-01.R49's bounded unknown-reset checks. Settings help
  explains that a reliable reset schedules continuation after that reset; otherwise Chuck may
  check hourly up to six times outside the interrupted conversation, and checks can use normal
  provider usage before actual continuation. Unsupported checking stays manual. No second
  toggle is introduced. Existing false values, immediate cancellation and failed-save behavior
  remain authoritative. The setting does not retroactively arm old unscheduled interruptions.

- **R60 (implemented 2026-10-19)** — Settings → Roles exposes R10's global `skip_permissions` as
  one **Default permissions** toggle, **Skip permission prompts**, read and written through the
  existing global configuration API. Its help says it applies to No persona and to personas that
  use default permissions, and that changes affect new launches only (R13). Persona forms and
  rows name the inheriting choice **Use default permissions** / **Default permissions** rather than
  a provider-sounding "global" setting. A pending or failed load disables the toggle; a failed save
  restores the saved value and shows the readable error. If a successful response reports a
  different `skip_permissions` value than requested, the editor retains that server value and
  explains that the policy was not saved. Chuck's policy remains independent of provider-native
  approval settings (R1).

- **R61 (implemented 2026-10-24)** — Fresh installations seed global `skip_permissions: true`. No persona
  and all other seeded personas inherit that policy through `skip_permissions: null`, so their
  default is to skip permission prompts. Existing configuration files and explicit persona
  overrides remain authoritative under R1/R14; this change does not migrate saved preferences
  or alter existing agents' frozen launch policy (R13).

- **R13.** Editing a role, project, backend, or the global config affects **new launches only**.
  A running agent and its ordinary resume/switch paths keep the frozen launch snapshot; an explicit
  federation refresh may re-resolve only the source-owned portion described by FS-08. A newly added
  role/project/backend is selectable in the New Agent modal without a server restart (config is
  read from disk on demand).

### 2.6 Seeded configuration

- **R14.** On `dashboard start`, `SeedIfAbsent` writes a default `config.json`, `backends.json`,
  `layout.json`, and the seeded roles (R50) — **only for targets absent on disk**.
  It never overwrites an existing file, so hand edits and older installs are preserved while newly
  shipped seed files appear. *(Amended 2026-11-22 by R66: "and one seeded project" is superseded;
  no project is seeded.)*
- **R15.** (Role set superseded by R50; project seed superseded by R66.) The six seeded roles were
  `agentdecker`, `implementer`, `reviewer`, `researcher`, `pm`, and `teammate`, each with
  `skip_permissions: null` (inherit). ~~The seeded project is `my-app` (`cwd: ~/Projects/my-app`).
  Because roles and a project are seeded, the onboarding role and project steps are already
  satisfied on a fresh install; the backend credential check is the operative gate (§3).~~ A fresh
  install has seeded roles but no project, so the onboarding Project step is a real step.
- **R66 (2026-11-22) — No placeholder project is seeded.** A fresh home has no project and an empty
  `default_project`. Existing homes keep every project they already have, including a formerly
  seeded `my-app`, and its saved default; seeding never deletes or rewrites one. Every surface
  that chooses a project tolerates zero projects with a real empty state that says what blocks the
  action and where to fix it (New Agent: add one in Settings → Projects; onboarding: the Project
  step). This supersedes R14's project seed and R15's pre-satisfied project step.
- **R41.** Every `dashboard start` writes the structured application log by appending to
  `$CHUCK_HOME/dashboard.log` (normally `~/.chuck/dashboard.log`), whether it runs in the
  foreground or with `--detach`. Foreground starts also mirror the same records to stderr. The log
  file is owner-only (`0600`), an existing broader mode is tightened before startup continues, and
  failure to establish the persistent log prevents the dashboard from starting.
- **R44 — superseded 2026-09-10.** The AgentDecker-only exact compatibility exception to R14 is
  replaced by R47, which applies the same exception to every seeded role. No guarantee it made was
  weakened; only its one-role scope was widened, and TS-11.R13 replaces TS-11.R6 as the mechanics
  owner.
- **R47 — The exact-prompt exception to R14 covers every seeded role.** After
  ordinary absent-only seeding and successful shared-skill package verification, startup may replace
  only the `system_prompt` field of any seeded role whose prompt bytes match one of the code-owned
  digests of prompts Chuck previously shipped for that same role id. The replacement is that
  role's current shipped seed prompt, taken from the same seed authority a fresh home writes, so no
  second copy of the text can drift from it. Every other field, every non-exact prompt, every role
  Chuck does not seed, and every unreadable or install-failed role remains untouched; one role's
  failure does not stop the others or startup, and a later verified startup retries normally. This
  remains a bounded catch-up rather than managed roles or recurring seed synchronization.
  FS-18.R12–R13 own the corrected prompt content and its user-visible limits; TS-11.R13 owns the
  comparison, the digest table, and the atomic write.
- **R48 — retired 2026-10-03:** Startup role conversion replaced by R52 and supervised cutover.
- **R52** — Chuck seeds `chucky`, displayed as **Chucky**, and pipeline-proposal
  authorization accepts that id, not `agentdecker`. There is no automatic legacy-role conversion,
  alias or existing-process identity repair. The operator's supervised cutover (FS-10.R25,
  retired 2026-11-22) preserved edited role content offline. Existing exact-match prompt refresh
  R47 remains, but the rename adds no legacy-role migration/digest machinery. Fresh and prepared
  homes use the same ordinary seeding and authorization paths.



- **R50 — Four lean shipped personas.** Superseding R14–R15 only for the
  shipped role set, a fresh home seeds the resident operator (`chucky`, FS-04.R52),
  `implementer`, `reviewer`, and `researcher`. Coordination is part of the resident operator's
  mandate; no separate coordinator, `pm`, or `teammate` is seeded. The default remains
  `implementer`, all four inherit the existing permission policy, and role editing retains its
  current fields and future-launch scope. FS-18.R16 owns their standing guidance. The separate
  R52 product rename governs the resident operator's eventual spelling; this change neither
  performs nor reverses that rename.
- **R51 — Consolidation preserves configured roles and references.** Existing
  `pm` and `teammate` files remain ordinary
  editable/selectable roles, including customized prompts. Their defaults, saved task or pipeline
  references, and existing agent/session identities are not deleted or remapped. Startup stops
  creating these two files when absent. Retained shipped roles receive new prompt text only under
  R47's exact-match, package-verified rule; customized prompts and every non-prompt field remain
  unchanged. Running sessions are not restarted and existing launch snapshots stay frozen under
  R13. All roles still receive the shared context in FS-18.R15 at its stated lifecycle boundary.

- **R54 — Default launches add no specialized persona.** A fresh home offers a
  **Default** role with an empty `system_prompt` and inherited global permission policy alongside
  the four specialized roles in R50. Fresh configuration chooses Default for ordinary new agents;
  desktop and phone New Agent setup and onboarding use that preference unless the operator or
  caller explicitly selects another role. Role definitions and the saved default remain local
  Chuck configuration exposed through the existing role/configuration surfaces. This supersedes
  R50 only for the seeded set and fresh default; existing role-editing contracts still apply.
  Existing installations switch a saved `implementer` default to Default once on upgrade; every
  other saved default is preserved. An operator may subsequently choose Implementer or another
  persona as their default without a later restart reversing that choice. Existing persona files,
  agent/session identities and saved explicit task, pipeline and Think Tank assignments are
  preserved. This is an explicit exception to R14's absent-only configuration seeding, limited to
  the saved default preference; R55 governs role-content conflicts and failures.

- **R55 — Default follows ordinary role ownership.** Default is seeded with empty
  persona text and inherited permissions, remains editable/selectable through existing role
  controls, and is recreated on startup if deleted, like other shipped roles. A deliberate edit
  can give it persona text or a permission override; Chuck does not overwrite that customization
  or claim it is still persona-free. Existing same-id role files are never replaced. Before the
  first upgrade selects Default automatically, its existing definition must have empty persona
  text, inherited permissions and awareness on. If it has conflicting custom text, a permission
  override or awareness off,
  startup reports an actionable conflict identifying the occupied role and leaves the saved
  default unchanged; the operator must preserve/rename the custom role or restore an empty
  Default before retrying. Read/write failures preserve existing content and report the failed
  upgrade; no running agents or explicit assignments are rewritten.

- **R56 — Personas choose Chuck awareness.** Persona create/edit offers a checkbox
  labelled **Chuck aware agent**, on by default for new personas and for older definitions with
  no saved choice. Directly beneath it show: **Adds Chuck operating guidance to the agent's system
  instructions.** The selection is saved with the local persona definition and round-trips through
  its existing configuration surface. Unchecked omits the shared prompt additions in FS-18.R20;
  persona text, project instructions, native provider guidance and available tools retain their
  contracts. Editing the checkbox affects newly launched agents, not existing agents or their
  history. The user explicitly chose persona configuration only: no awareness control or override
  appears in agent creation, even in Advanced, and No persona always remains Chuck aware. This
  is an exceptional opt-out, not a promoted launch choice or awareness-status badge.

- **R57 — The internal default is absent from persona management.** Superseding
  R54–R55 only for first-party presentation, ordinary persona lists/editors do not expose the
  canonical internal Default entry as an editable persona. Canonical means the internal default
  id, empty persona text, inherited permissions and awareness on. Persona choice controls represent the empty
  choice as **No persona**, and first-party agent identity displays use that wording wherever
  they would otherwise name Default. Custom/specialized personas keep their existing identity
  and editing scope. Hiding internal identity does not authorize overwriting any customized role
  file, changing its permissions or mislabelling nonempty persona content as No persona.
  An occupied customized same-id role remains ordinary user-owned content and is labelled with
  its configured title as a custom persona, rather than hidden or represented as No persona.
  If the canonical empty choice is unavailable, No persona cannot silently launch that custom
  content; preserve the existing conflict/repair path in R55.

### 2.7 Onboarding wizard

- **R16 — retired 2026-07-22:** The no-exit first-run wizard was replaced by the explicit
  **Set up later** completion path in R32. The wizard remains protected from accidental outside-click
  or Escape dismissal.
- **R17.** The Backend step edits the seeded backend for the chosen type, saves via `PUT
  /api/backends`, and only advances when the returned credential status for that backend is `ok`; a
  non-`ok` status is shown inline with provider-specific, human-readable next steps (install the
  missing adapter, run guided sign-in, or add an API key) and blocks advance. The save keeps every
  saved default flag; only after the chosen backend's status is `ok` does a follow-up save make it
  the default, so an unready choice or a repeated **Check again** never replaces the default.
- **R18.** The Project step creates the user's first project (no project is seeded, R66). Its id
  is server-derived (R31) and read back from the create response, then carried into the Launch
  step's default selection.
- **R19.** The Config step is the optional Claude/Codex federation entry point (FS-08). It is
  client-side and skippable; it is not tracked in the server-side onboarding flags, so a returning
  user resumes past it with Continue.
- **R20.** The Launch step launches the first agent (`POST /api/sessions`, interface `chat`) and, on
  success, sets `onboarding_complete: true` via `PUT /api/config`, then closes the wizard and opens
  the launched agent's chat. When the launch uses the project created in the Project step, the same
  completion write also sets it as `default_project`. A resumed wizard (R67) that no longer knows
  which project it created sets the launched project as `default_project` only when the saved
  default is empty or not an active project; a usable saved default is kept.

- **R43** — Settings expose the install-wide task concurrency budget: how many agent
  runtimes Chuck may bring up for dependent work at one time, defaulting to ten (FS-16.R7, R21).
  It is a single positive integer, validated and persisted like every other setting on this screen,
  and it never counts or affects agents a person launches or resumes themselves.

- **R49 (shipped 2026-09-26) — Optional configuration linking is compact and provider-aware.** After Project,
  Claude/Codex onboarding offers FS-08.R36's compact native-configuration connection and
  Antigravity offers FS-08.R38's explicit Preview and Connect. Other provider types proceed
  directly to Launch. This supersedes
  only R19/R23/R32's universal four-step presentation: the guided sequence is Backend → Project →
  optional provider-supported Config → Launch. Readiness, project selection, the mounted-wizard
  latch, Set up later, and completion writes keep their existing contracts. Returning/resuming
  onboarding derives the selected configured backend and its actual type before deciding whether
  Config applies; it never silently links a different provider through a hard-coded fallback.

## 3. States & transitions

- **R21.** `GET /api/config` computes an `onboarding` block with per-step `{done, detail}` for
  `backend`, `project`, and `role`, and a top-level `satisfied` = backend.done && project.done &&
  role.done. `role.done`/`project.done` mean ≥ 1 role/project exists on disk. `backend.done` means
  `backends.json` parses at version 2 with a default backend whose default model's credential check
  returns `ok`.
- **R22.** If `onboarding_complete` is already `true`, `satisfied` is forced true regardless of the
  computed steps, so a user who once completed setup is never re-gated by a later transient
  credential failure.
- **R23.** *(First sentence superseded 2026-11-22 by R67.)* ~~Before the wizard opens, the gate is
  satisfied for rendering purposes when either the server reports `satisfied` or
  `onboarding_complete` is true.~~ The wizard opens whenever `onboarding_complete` is not true. Once
  open, that mounted wizard stays latched through Backend, Project, Config, and Launch even if a
  config poll reports `satisfied`; only successful Launch completion or Set up later (R32) sets its
  session-local "dismissed" flag and closes it. Once dismissed, the dashboard renders and the wizard
  does not reappear during that mounted browser session.
- **R67 (2026-11-22) — Only saved completion ends first-run setup.** The dashboard gate opens the
  wizard whenever `onboarding_complete` is false, including after a reload mid-wizard. The
  computed `satisfied` readiness (R21–R22) is progress, not completion. A reopened wizard resumes at
  the first step the server does not report done — Backend, then Project, then optional Config
  (R49), then Launch — and never re-saves a passing backend or creates a second project. Launch
  completion (R20) and Set up later (R32) both write `onboarding_complete: true`, so neither path
  reopens the wizard. *Compatibility:* a home already used before this rule must not be newly
  gated. The durable evidence of use is **at least one agent record, live or archived**. On
  `dashboard start`, if `onboarding_complete` is false and such a record exists, the server sets
  `onboarding_complete: true` once through the same merge-preserving atomic config write as
  `PUT /api/config`; an absent or unreadable `config.json` is left untouched. A home with seeded
  configuration but no agent opens the wizard at its first incomplete step, with Set up later
  available. This upgrade backfill excludes R62's fresh first-chat homes: a launched chat awaiting
  completion remains recoverable until completion or Set up later is saved.
- **R24.** The backend credential result feeding `backend.done` is cached for 60s and invalidated
  whenever `backends.json` is saved or `onboarding_complete` is written, so edits re-evaluate the
  gate promptly.

## 4. Edge cases & errors

- **R25.** Creating a role/project whose id already exists returns `409 already_exists`. `PUT`/`DELETE`
  on an absent id returns `404 not_found`.
- **R26.** Validation failures return `400` with the envelope `{error:"validation_failed", errors:[{field,code,message}]}`.
  A malformed request body is reported as a `bad_request` field error in the same envelope.
- **R27.** Ids that would escape the config directory (slashes, dots, encoded `%2e`, uppercase,
  whitespace) are rejected by the slug rule before any filesystem access — no path traversal reaches
  disk.
- **R28.** `DELETE` of a role/project referenced by a **running** agent returns `409 in_use` with the
  offending agent ids and a hint to retry with `?force=true`. The Settings UI surfaces this as a
  confirm dialog listing the agents; on confirm it re-issues the delete with `force=true`. `force`
  deletes only the definition — running agents keep their already-composed config and are unaffected.
  Any non-409 delete failure (offline/500) is surfaced as an error toast, never a silent no-op.
- **R37.** Settings destructive actions use core application dialogs rather than browser
  `confirm()` (FS-12.R26). Deleting a role or project, archiving a project, and the in-use (409)
  force follow-up (R28) each open a consequence-aware confirmation dialog. The in-use dialog lists
  the offending running agent ids and, on confirm, re-issues the delete with `force=true`. Cancel
  performs no action; each confirmed action issues the same request as today.
- **R29.** In the Launch step, if the agent launches but the follow-up `onboarding_complete` write
  fails, the wizard stays visible, keeps the launched agent, and surfaces the write error (it does
  not silently claim completion).
- **R30.** A `cwd` that does not exist yet is accepted on save with a `cwd_not_found` warning shown
  next to the field (R7); an existing home's formerly seeded `my-app` project's missing `cwd` is
  only explained after a launch against it fails (see Deviations). In the onboarding Project step the created project's
  warning holds the step: the fields lock (the project already exists) and **Continue anyway**
  advances, so the step never advances past an unseen warning nor creates a duplicate project.
- **R32** — An unsatisfied onboarding wizard has an explicit **Set up later** action.
  It sets `onboarding_complete: true`, closes the wizard, and opens the dashboard without creating
  a project, changing a backend/model catalog, or launching an agent. The wizard remains modal and
  cannot be dismissed by outside click or Escape; its ordinary completion path remains **Backend →
  Project → Config → Launch**. If writing completion fails, it stays open and reports the failure.
- **R33** — The Backend step presents backend type and credential choices, but no
  editable Chuck model id or provider model string. It uses the chosen backend's existing
  default model; people edit model catalogs and defaults later in Settings → Backends.
- **R34** — Claude and Codex onboarding gives provider-specific guidance to sign in
  outside Chuck, then offers **Check again** to refresh readiness. Chuck does not launch,
  proxy, display, receive, or store a native sign-in flow or credential. Unready, unavailable, and
  failed readiness results leave the wizard open with retryable guidance and the Set up later action.
  An installed adapter that cannot answer the readiness check is an unavailable result with
  compatibility guidance, never a credential failure, so the wizard does not send the operator to
  repair credentials that are fine. Codex retains OpenAI API-key configuration as an alternative to
  native sign-in; it is not required for a successfully signed-in Codex CLI.

- **R62** `(implemented 2026-11-24)` — On first dashboard use with fresh Chuck configuration, Chuck discovers
  and checks the seeded Claude and Codex backends independently using the executable, native
  sign-in or applicable configured API-key route that each will use for a new chat. Setup reports
  each provider's outcome as it arrives. As soon as a provider is ready, the person can proceed
  to their first chat, even while the other provider is checking or needs repair. The chat uses
  the configured default if it is ready and known when the form opens, otherwise it preselects a
  known-ready provider. The person can select either ready provider. A late result never replaces
  a provider the person selected. When the configured default becomes ready after the form
  preselected another provider automatically, the default replaces that preselection. Discovery creates no extra backend and requires no settings save.
  Launch sends the chosen backend explicitly. Completing the first chat setup makes that
  provider the default for new agents if the catalog still has its original seeded default
  and no user-selected default. The form says when the selection will become the default.
  The ordinary backend catalog reports that saved default to API clients. Completed setups
  and existing saved choices retain their current behavior. This replaces R17 and R21's
  default-only gate for fresh Claude/Codex setup. Other backend types retain their explicit
  setup path. Antigravity is explicitly added through R40 or selected by its saved backend ID
  under FS-09.R92. First chat can check the selected model, import model choices, and try chat when
  the installed CLI cannot report sign-in. A confirmed sign-in does not guarantee model access.

- **R63** `(implemented 2026-11-24)` — First-run recovery distinguishes a missing executable, an incompatible
  installation, sign-in needed, and a check that could not complete. Each offers the relevant
  next action. For a missing installed CLI, offer **Use Chuck bundle** when available and retain
  official install guidance. Choosing the bundle saves the provider choice in Chuck's backend
  configuration and checks that provider in the same action. For sign-in needed, show the
  existing provider-specific sign-in instructions and **Check again**. Checking never opens a
  login flow or sends a model prompt. A failed check is retryable without losing input or blocking
  a ready provider. A provider setup error includes the backend Settings link in FS-09.R85.
  Returning from Settings checks the affected provider again and retains the folder, provider
  choice and any completed setup steps. **Set up later** remains available under R32.

- **R64** `(implemented 2026-11-24)` — With a ready backend, show one **Start chat** form with the selected
  provider and project. Use a configured, launchable project when available, otherwise ask the
  person to pick a folder before starting. An unusable seeded path does not qualify as a ready
  project. Opening the form creates no project or chat. A new project's folder must be an existing
  directory named by an absolute or `~/` path. Otherwise **Start chat** explains the problem,
  creates nothing and leaves the folder editable. The person's explicit **Start chat**
  creates the selected project when needed and opens the new chat using the ordinary launch
  defaults. Preserve the folder and provider on failure, and resume from the last successful
  step without duplicating the project or chat. If a launch response is lost, explain how to
  check for the chat before starting another. Completion uses the existing Chuck configuration
  flag and prevents a future setup gate. Completion retains R20's project-default behavior:
  fill an unset or unusable default with the confirmed launched project and preserve a usable
  saved default. The form adds no required federation step. Explicit
  native configuration linking remains available under FS-08.R34 without being a prerequisite
  to the first chat. This replaces the fresh Claude/Codex wizard sequence in R18–R20 and R32.

- **R65** `(implemented 2026-11-24)` — The **Add backend** dialog has one primary **Add backend** action. Pick a
  provider and accept or edit its suggested name. For Claude and Codex, an optional unchecked
  **Use my native configuration** choice invokes the existing R40/FS-08.R34 connection in that
  action. The dialog identifies the native-setup read before submission. Creation and linking
  failures retain R40's distinct recovery states. This replaces R40's alternate submit action.

- **R68 — Keep unsaved Settings edits across section changes.** Switching Settings sections
  and returning keeps the in-progress form values for as long as Settings remains open.

## 5. Acceptance criteria

- **A1.** Role create/edit/delete round-trips through the API preserving all fields including
  tri-state `skip_permissions`. *Verified:* `TestRolesCRUDRoundTrip`.
- **A2.** A newly created role is selectable in the New Agent flow without a server restart.
  *Verified:* `TestSelectableWithoutRestart` (and journey J9).
- **A3.** Project create/edit/delete round-trips; an unknown `cwd` yields a warning, not an error.
  *Verified:* `TestProjectsCRUDRoundTrip`, `TestProjectsCwdNotFoundIsWarningNotError`.
- **A4.** Invalid input (missing title, bad slug, out-of-range color) returns the `400` field-error
  envelope. *Verified:* `TestRolesValidationFailures`, `TestProjectsValidationFailures`.
- **A5.** Path-traversal ids are rejected before disk access, including percent-encoded dots.
  *Verified:* `TestPathTraversalRejected`, `TestPathTraversalEncodedDots`.
- **A6.** Deleting a role/project in use returns `409 in_use` with agent ids; `force=true` completes
  the delete without affecting running agents. *Verified:* `TestRolesInUseGuard`,
  `TestProjectsInUseGuard`.
- **A7.** The seeded roles (R50) seed on a fresh home and are never clobbered on a populated one;
  *(amended 2026-11-22 by R66)* no project seeds, and an existing project survives re-seeding.
  *Verified:* `TestRolesSeeded`, `TestProjectsSeeded`, `TestBackendsSeeded`,
  `TestSeedIfAbsentNoClobber`.
- **A8.** The onboarding gate is unsatisfied on an empty store, satisfied when all steps pass, held
  open by bad backend credentials, and overridden by `onboarding_complete`. *Verified:*
  `TestGetConfigEmptyStoreNotSatisfied`, `TestGetConfigSatisfiedWhenAllStepsDone`,
  `TestGetConfigBadCredsMakesBackendNotDone`, `TestGetConfigOnboardingCompleteOverridesGate`.
- **A9.** `PUT /api/config` merges only the user-editable subset, rejects `version`/`port`, and
  persists notification settings. A failed notification read prevents editing until Retry succeeds.
  If separate mute saves overlap, both changes persist and other preferences retain their values.
  *Verified:* `NotificationsEditor.test.tsx`, `TestPutConfigMergesFields`,
  `TestPutConfigRejectsImmutableFields`, `TestPutConfigPersistsNotificationSettings`.
- **A10 — retired 2026-07-22:** Replaced by A12–A14, which cover both the ordinary guided launch
  and explicit Set up later paths.
- **A11.** Creating a project without an id derives a valid, immutable `slug(title)-<timestamp>` id
  from the title; an explicitly supplied id is still honored and validated. *Verified:*
  `TestGenerateProjectID`, `TestProjectsAutoGeneratedID`.
- **A12** — The ordinary onboarding path keeps the wizard mounted across a false→true
  config refresh and walks a fresh install from ready backend credentials through project creation
  to a first running agent. *Verified:* `ui/src/features/onboarding/OnboardingGate.test.tsx` and
  journey J2.
- **A13** — Set up later completes onboarding and reveals the dashboard without a
  project create, backend save, catalog/default-model change, or session launch; a completion-write
  failure remains visible and retryable. *Verified:* `OnboardingGate.test.tsx` and journey J2.
- **A14** — Claude/Codex provider-specific sign-in guidance and Check again safely
  report unready/unavailable/failed/ready states; Codex can instead validate an API key. An adapter
  that rejects the readiness argv reports the unavailable compatibility state rather than a
  credential failure, and its guidance stays retryable. The Backend
  step contains neither an editable model id nor provider model string. *Verified:* `BackendStep.test.tsx`,
  `TestClaudeProberReportsIncompatibleCLIAsSkipped`, other credential-check tests, and journey J2
  with a fake provider.
- **A15.** Project archive state round-trips through the project config API and survives
  restart; an older project file without the field is active by default. — config/server/UI regressions.
- **A16.** When `default_project` names an archived project, launch selectors show only
  active projects with no archived default preselected, onboarding reports no project ready when no
  active project exists, and restoring the default makes it eligible again without changing
  `config.json`. — config/readiness and launch-selector regressions; J2, J5, J14.
- **A17.** (R37) The role/project delete, force-delete-in-use, and project-archive dialogs render
  their consequence and agent list, issue the same requests on confirm, and no-op on Cancel. —
  `RolesEditor`/`ProjectsEditor` component tests and the FS-12.A8 guard.
- **A18** — (R38) The appearance preference round-trips through the global
  configuration surface, survives restart, defaults to Core when absent, and rejects or safely
  recovers from unsupported values as required by FS-12.R32. — configuration/API regressions and
  FS-12.A9–A11.
- **A19** — (R39) The Settings/onboarding project forms and the dashboard project menu
  present the six-preset swatch picker with no free-form channel inputs; selecting a preset persists
  its RGB triple through the existing project API and round-trips unchanged, and a newly created
  project defaults to the first preset. — `ProjectForm` and `ProjectDashboard` component tests; J2, J5.
- **A20** — (R40) Add backend is cancellable before submission; choosing a type produces
  only that provider's matching suggested name and canonical valid starter model; and item-scoped
  create adds exactly one backend without persisting, replacing, or discarding an unrelated dirty
  Settings draft. **Create and use my configuration** returns a connected Claude/Codex backend only
  after FS-08.A11 succeeds. A connection failure instead leaves the new backend saved, unbound,
  visible, and retryable; closing after that failure preserves it. *Verify by* dialog/editor tests
  for dirty-draft preservation, validation/initial-write failure, cancel, create-only success,
  create-and-connect success, create-and-connect failure/retry, and ordinary later edit/delete.
  Change or add a backend in a second tab, then create a different backend in the first tab.
  The first tab must keep its unsaved edits and refuse a complete save of the stale catalog.
- **A21.** (R41) Foreground logging appends each JSON record to `dashboard.log` while mirroring it to
  the terminal, repeated starts preserve prior records, and the file is created or tightened to
  `0600`; detached-child logging uses its redirected stderr as the single file sink so records are
  not duplicated. — `TestDashboardLoggerForegroundPersistsAndMirrors`,
  `TestDashboardLoggerAppendsAndTightensPermissions`, `TestDashboardLoggerDaemonUsesRedirectedStderr`.
- **A22.** (R42) Settings project create/edit can browse for `cwd` and each new
  `add_dirs` entry, onboarding can browse for `cwd`, and every surface can select, cancel without
  changing the existing value, and still type or edit a path manually. A selected additional
  directory is not part of the form until Add is invoked, and selection alone never writes project
  configuration. — project-form and onboarding component tests plus the project-creation journeys
  in J2 and J9.

- **A23** (R43) — The task concurrency budget round-trips through settings with its
  default of ten, rejects a non-positive value without persisting it, and is read back by the
  dispatcher: settings UI and API tests.
- **A24** (R44) — The exact legacy AgentDecker prompt migrates once while preserving
  every non-prompt field; a one-byte edit, custom/empty prompt, another or missing role, and any
  read/write failure leave configuration unchanged. Package verification failure also leaves the
  exact prompt unchanged, and a later verified startup migrates it once. — config
  seeding/migration regressions.


- **A25** (R45) — `base_branch` and `setup_command` round-trip through the project API
  and the Settings project form, a legacy project file without them reads as empty and saves
  untouched fields unchanged, and neither field alters a launch snapshot. — project-form component
  tests and config API tests.

- **A26** (R46) — `message_budget_per_turn` round-trips through `GET`/`PUT
  /api/config`; a config file without it reads as the default and a partial merge leaves the other
  global fields untouched; an absent or invalid on-disk value reads as the default, while a
  non-numeric, zero, or negative submitted value is rejected without changing the stored budget. —
  config API tests.
- **A27** (R47) — The exact-prompt replacement runs for every seeded role, not
  only `agentdecker`: a stored prompt matching a previously shipped digest for its own role id is
  replaced with that role's current seeded prompt while every other field is preserved
  byte-for-byte, and a digest belonging to a different role never matches. Absent-only seeding
  (R14, A7) is otherwise unchanged, so a populated home is still never clobbered. *Verified:*
  `TestMigrateSupersededRolePromptsExactOnly`, `TestMigrateSupersededRolePromptsSkipsUnseededRole`;
  FS-18.A9 covers the per-role failure isolation and package gating.
- **A28 — retired 2026-10-03:** Automatic role migration replaced by A32 and FS-10.A14.
- **A32** (R52) — A fresh home seeds Chucky and pipeline-proposal authorization
  accepts `chucky` and rejects `agentdecker`; a prepared customized Chucky role survives
  startup unchanged under R47. *Verify by* seed/pipeline authorization fixtures.

- **A29 (shipped 2026-09-26)** (R49) — Component tests exercise Claude and Codex with the compact Config step,
  and OpenCode with Project → Launch and a matching progress indicator. A resumed wizard
  with a configured Codex backend links Codex rather than the initial Claude fallback. Polls cannot
  eject an open wizard, pending link mutations cannot race Continue, and Set up later/completion
  still issue only their existing writes. *Verify by* onboarding tests and FS-12.A24's rendered pass.

- **A30** (R50, FS-18.R16) — On a fresh home the role API, Settings and New Agent
  expose exactly the four shipped personas, with implementer as default and inherited permissions.
  A researcher can be selected for either an internal feature investigation or external
  documentation research without choosing another persona. *Verify by* seed/config API tests and
  a focused role-selection check; role-content evaluation is FS-18.A12.
- **A31** (R47, R51) — Upgrading a fixture with an exact shipped retained prompt,
  a customized reviewer, legacy `pm`/`teammate` roles, a legacy default and saved task/pipeline
  references updates only the exact retained prompt. Legacy roles remain usable, missing legacy
  files are not recreated, and references, custom fields and session snapshots remain unchanged.
  *Verify by* migration, seed idempotence, reference-resolution and resume fixtures, including
  unavailable-skill and per-role failure cases.

- **A33 (implemented 2026-10-11)** (R53) — Fresh configuration and an older file with no field both read enabled;
  explicit false survives read/save/restart. Settings toggles immediately affect pending schedules
  across ordinary/task/pipeline/room agents; a failed write restores the saved value, while a partial
  cancellation failure keeps the persisted false value and exposes its reason. Unrelated config and
  frozen sessions remain intact. *Verify:* config/API and Settings
  tests plus the FS-01.A26 browser journey. Implementation: `internal/config/appconfig.go`,
  `internal/config/appconfig_test.go`, `internal/server/config_handlers.go` (`handlePutConfig`),
  `internal/server/quota_http_test.go`, `ui/src/schemas/config.ts`,
  `ui/src/features/settings/QuotaContinuationEditor.tsx`, and
  `ui/src/features/settings/QuotaContinuationEditor.test.tsx`.

- **A34** (R54) — On a fresh home, inspect the role/configuration API and Settings:
  Default has no persona text, inherits permissions, and is the saved ordinary launch default;
  all four specialized roles remain available. Select a custom default and verify desktop,
  phone and onboarding use it, while an explicit launch role wins. *Verify:* configuration seed/API
  tests and the FS-01.A29 selection journeys.

- **A35** (R54–R55) — Upgrade a home with saved Implementer: only its default preference
  changes and Default is seeded empty with inherited permissions. Restart, explicitly select
  Implementer as the default, and restart again: that later choice survives. Upgrade homes with
  other defaults; preserve them and all role content, existing agents, frozen sessions and explicit
  automation assignments. Exercise an occupied customized `default` id, corrupt/unreadable config,
  role-write/config-write/completion-write failures and retry: no custom role is overwritten, no
  dangling default or completed-upgrade claim appears, and diagnostics identify the repair.
  After successful upgrade, editing/deleting Default retains ordinary role behavior. *Verify:*
  real config fixtures, startup/failure-injection tests and focused role/configuration API tests.

- **A36** (R56–R57, FS-01.R47) — Create and edit a persona with Chuck aware agent
  checked/unchecked; inspect its saved choice and launch a new agent. Missing legacy choices
  display checked. Confirm the explanatory sentence appears beneath the checkbox and is
  associated with it accessibly; failed saves retain the checkbox/draft. Existing agents retain
  their choice. Settings and persona selectors do not expose an internal Default persona; No
  persona selection contributes no persona text and stays aware. No creation form exposes an
  awareness control or override, including Advanced. A customized occupied default id remains
  named user content rather than a silently substituted No persona choice. *Verify:* role/configuration API fixtures,
  persona-editor component tests and the FS-01.A30 rendered journey.

- **A37** (R58) — In desktop Settings → Roles, select a default persona, select another,
  and clear the selected checkbox. Only the saved persona is checked; clearing saves the
  canonical `default` choice and a newly opened New Agent setup selects No persona. Reloading
  retains the preference. Pending/loading reads prevent writes; failed reads/saves explain the
  error, retain the saved selection and allow retry. Config updates contain only `default_role`.
  A customized occupied `default` remains visible and cannot be used as the No persona fallback.
  *Verify:* focused Settings component and New Agent selection tests.

- **A38 (implemented 2026-10-17)** (R59, FS-01.R49–R50) — Existing enabled/disabled configurations retain their
  value; Settings describes both known-reset schedules and the bounded unknown-reset policy.
  Disabling cancels either pending kind on desktop and phone, while a failed save reports the
  actual saved policy. *Verify:* configuration/API and focused Settings/recovery component tests,
  plus FS-01.A33's rendered journey.

- **A39 (implemented 2026-10-19)** (R60) — In Settings → Roles, toggle **Skip permission prompts**
  on and off: each change sends only `skip_permissions` and reloading shows the saved value. A
  failed save restores the prior value and shows the server reason; a successful response that
  leaves the policy unchanged also shows a readable save error while retaining the returned value.
  The persona form's inheriting option reads **Use default permissions**. *Verify:*
  `PermissionPolicyEditor.test.tsx` and
  `RoleForm.test.tsx`; `TestPutConfigSkipPermissionsRoundTripsAndPreservesOmission` verifies the
  real configuration handler persists both boolean values, preserves the policy when omitted,
  and supplies the saved policy to the next launch without restarting the server.

- **A40 (implemented 2026-10-24)** (R61) — Seed an empty home and read its configuration from disk: global
  `skip_permissions` is true and all five seeded personas inherit it. Set the saved global policy
  and a persona override to false, seed again, and verify both choices survive. *Verify:*
  `TestSeedIfAbsentNoClobber`, with `TestResolveSkip` retaining role-over-global precedence.

- **A41** `(planned)` (R62–R64) — Open packaged Chuck with a fresh home and just Claude ready,
  then repeat with just Codex ready. Get to the first chat by choosing a folder and starting it.
  The ready provider is used without a settings visit, credential entry or federation step, and
  it remains usable while the other provider is slow or unavailable. With both ready, either can
  start the chat. A late result never replaces an existing selection. After a Codex-only first
  chat, opening New Agent preselects Codex. A concurrently set user default is preserved.
  *Verify:* deterministic server and rendered onboarding journeys, plus one clean-home packaged
  first chat per provider using an existing native sign-in.

- **A42** `(planned)` (R62–R64) — With neither provider ready, distinguish missing CLI, missing
  sign-in and unavailable checks. Use an available bundle or complete sign-in externally and
  retry the affected provider without losing setup progress. A source build without a bundle
  offers install guidance. Follow a provider setup error's link to the affected backend, repair
  it there and return to the preserved setup. **Set up later** still opens the dashboard. Existing
  configured homes keep their saved choices. *Verify:* server and rendered recovery journeys and
  a packaged missing-CLI bundle check.

- **A43** `(planned)` (R64) — A seeded project with a missing folder cannot satisfy first-chat
  setup. Choose a real folder by keyboard, then exercise launch failure and a completion-write
  failure after launch. Retrying retains the choice and creates at most one project and one
  chat. Reloading after successful completion opens the dashboard without the wizard. *Verify:*
  rendered journey and server/API failure and retry coverage.

- **A44** `(planned)` (R65) — Add a Claude or Codex backend from Settings with one submit, first
  with the ordinary starter and then with the explicit native configuration choice. Verify a
  failed link leaves the created backend saved and offers a retry. Unrelated unsaved edits survive
  both paths. *Verify:* rendered Settings journey and existing create API contract coverage.

- **A45 (implemented 2026-11-22)** (R66, R67, R20) — A fresh home lists no projects, names no
  default project and reports the Project step not done. With a passing backend and an existing
  project but `onboarding_complete` false, a reload reopens the wizard at Launch without saving the
  backend or creating a project; the resumed Launch fills an empty or stale `default_project`
  with the launched project and keeps a usable one. New Agent with no active project shows an
  empty state naming Settings → Projects and keeps Launch disabled. Only a saved
  `onboarding_complete` renders the dashboard. *Verified:* `TestProjectsSeeded`,
  `TestSeedIfAbsentNoClobber`, `OnboardingGate.test.tsx` "reopens a reloaded wizard at Launch…",
  `LaunchStep.test.tsx` "resumed completion…", `NewAgentModal.test.tsx` "shows an empty state…".
- **A46 (implemented 2026-11-22)** (R67) — A home with no agent stays incomplete; once it has an
  (archived) agent, the startup backfill writes `onboarding_complete: true` exactly once and every
  other saved config field is unchanged, so the used home is not gated. *Verified:*
  `TestBackfillOnboardingCompletionForUsedHome`.
- **A47.** In Settings, fail the Roles, Projects or Backends collection read before any
  data loads. Show a read error and Retry. Once the read succeeds, show the saved entries or the
  empty state reported by the collection. In role and project forms, the visible labels name their
  text, prompt, directory and select controls and activate the associated input.

- **A48 (R68)** — Change the task concurrency limit and a backend name or environment row.
  Switch sections and return to each. Verify the edits are present and only a Save applies them.

## 6. Deviations & open decisions

- **Persona-free default (implemented 2026-10-10):** The user confirmed that Implementer must stop
  being the default and approved the remaining scope. R54–R57/A34–A36 are implemented under
  the finished `agents-without-a-persona-by-default` change (Git history).
  Empty text is the seed contract; deliberate role edits retain ordinary ownership semantics.
  The user confirmed R56–R57/A36's persona-configuration-only scope: awareness is an edge-case
  opt-out, not an agent-creation control. No persona stays aware. TS-02.R44, TS-03.R59,
  TS-08.R120 and TS-11.R22 own the revised implementation contract; prior rules apply
  except where these additions explicitly supersede their presentation/unconditional delivery.

- **Invalid seeded-project `cwd`.** Fresh homes no longer seed a project (R66). An existing home's
  formerly seeded `my-app` with an invalid `cwd` is still explained only after a launch fails rather
  than by preflight; reverse that part by adding a stricter preflight.
- **Federation Config step scope.** The wizard's Config step and Settings' config-source panel are
  the entry points to Claude/Codex federation, which has its own gated/deferred behavior (e.g.
  detached import returns `501`). Those specifics are owned by **FS-08**, not this spec.
- ~~The onboarding role/project steps are effectively always pre-satisfied on a fresh install because
  roles and a project seed unconditionally (R15); the operative gate is the backend credential check.~~
  Superseded 2026-11-22 by R66/R67: only the role step is pre-satisfied; the gate is the saved
  `onboarding_complete` flag.
- **Confirmed archived-project boundary.** R35–R36 preserve project data and a dormant archived
  default while excluding archived projects from launch selectors. Launch, resume, restore, and
  pipeline rejection use TS-03.R20; storage and transition ordering use TS-02.R20.

## 7. Traceability

- **Config types & seeding:** `internal/config/types.go`, `internal/config/seed.go`
  (`SeedIfAbsent`, `seedRoles`, `DefaultConfig`); the R67 compatibility backfill is
  `backfillOnboardingCompletion` in `internal/server/config_handlers.go`, run from `Server.Start`.
- **Seed-prompt compatibility:** FS-18.R13/A5/A9 and TS-11.R13 define R47/A27's exact-only
  migration without weakening absent-only seeding for any other role or file.
- **Validation & id derivation:** `internal/config/validate.go` (`ValidSlug`, `ValidateRole`,
  `ValidateProject`, `GenerateProjectID`); `handlePostProject` in
  `internal/server/config_handlers.go` derives the id when none is supplied (R31).
- **Handlers:** `internal/server/config_handlers.go` (role/project/backends/config handlers,
  `computeOnboarding`, `computeBackendStep`, `cachedCredCheck`), `onboardingCacheTTL` in
  `internal/server/server.go`.
- **UI:** `ui/src/features/settings/` (`SettingsPage`, `RolesEditor`, `RoleForm`, `ProjectsEditor`,
  `ProjectForm`, `BackendsEditor`, `AppearanceEditor`), `ui/src/features/onboarding/` (`OnboardingGate`,
  `OnboardingWizard`, `steps/`).
- **Archive eligibility:** `internal/server/config_handlers.go` (`computeOnboarding`),
  `ui/src/features/settings/ProjectsEditor.tsx`, `NewAgentModal.tsx`, `LaunchStep.tsx`, and
  `RunStartForm.tsx`.
- **Set up later & provider guidance:** `OnboardingWizard` owns the completion escape hatch (R32);
  `steps/BackendStep.tsx` holds the provider sign-in guidance and Check again (R33, R34), naming the
  `chuck auth` selectors that `internal/backend/providerauth` owns.
- **Dashboard logging (R41/A21):** `internal/cli/dashboard.go` establishes the shared persistent
  logger; `internal/cli/cli_test.go` covers foreground mirroring, append/permission behavior,
  unavailable paths, and the detached child's single redirected sink.
- **Worktree project fields (R45/A25):** `internal/config/types.go` (`Project.BaseBranch`,
  `Project.SetupCommand`), the project bodies in `internal/server/config_handlers.go`,
  `ui/src/schemas/project.ts`, and `ui/src/features/settings/ProjectForm.tsx`; regressions in
  `internal/server/worktree_projects_test.go` and `ui/src/features/settings/ProjectsEditor.test.tsx`.
- **Key regression tests:** `internal/server/config_handlers_test.go`,
  `internal/server/config_endpoint_test.go`, `internal/config/config_test.go`
  (`TestSeedIfAbsentNoClobber`), `ui/src/features/onboarding/OnboardingGate.test.tsx` (A12, A13),
  `ui/src/features/onboarding/steps/BackendStep.test.tsx` (A14), and
  `ProjectsEditor.test.tsx` "shows archived state and restores the project from Settings",
  `internal/config/appconfig_test.go`, and `AppearanceEditor.test.tsx` (A18).
- **Backend creation (R40/A20):** `internal/server/backend_create.go`,
  `internal/config/seed.go` (`StarterBackend`),
  `ui/src/features/settings/AddBackendDialog.tsx`, and the merge into
  `ui/src/features/settings/BackendsEditor.tsx`; pinned by
  `internal/server/backend_create_test.go`, `internal/config/backendcreate_test.go`, and
  `BackendsEditor.test.tsx`.
- **Directory browsing (R42/A22):** one shared control,
  `ui/src/components/ui/BrowseDirectoryButton.tsx`, consumed by `ProjectForm.tsx` (cwd and the
  pending `add_dirs` entry) and `steps/ProjectStep.tsx`; `pickDirectory` in `ui/src/api/config.ts`
  over `internal/server/directory_picker.go` (TS-03.R26, TS-05.R15). Pinned by the three browse
  cases in `ProjectsEditor.test.tsx` and one in `ProjectStep.test.tsx`.
