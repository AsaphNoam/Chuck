# TS-01 — Architecture

**Status:** Partial
**Code:** `internal/server`, `internal/runtime`, `internal/state`, `internal/index`, `internal/bus`, `internal/config`, `internal/configsource`, `internal/messaging`, `internal/contextref`, `internal/pipeline`, `internal/backend`, `internal/archive`, `internal/transcript`, `internal/cli`, `ui/src`
**Absorbed:** architecture contract from [`agent-dashboard-prd.md`](../../archive/agent-dashboard-prd.md); rationale remains in [`architecture-decisions.md`](../../architecture-decisions.md) D1–D5

## 1. Scope

The system boundaries: which processes exist, which packages own which responsibility, how the two runtimes are abstracted, where the source of truth for each kind of data lives, and how live state flows from producer to browser. It is the authoritative statement of the seams the review history keeps stress-testing (launch/resume/switch composition, sole-writer state, stable identity). It does **not** cover wire formats (TS-03/TS-04), schema/migrations (TS-02), the security boundary (TS-05), build/test (TS-06), or the planned product-managed agent-knowledge package and overlay (TS-11).

Relationship to sibling docs: `docs/architecture-decisions.md` (D1–D5) is the **rationale record** — why each choice was made and what was rejected; it is not overridden here. `architecture-flow.md` is descriptive orientation and has known drift (§5). Where either disagrees with this spec on a binding architectural contract, this spec wins.

## 2. Design & constraints

**R1 — Two long-lived processes plus agent CLIs, all local.** The runtime topology is: browser UI
(React/Vite, served by the Go binary) ⇄ REST + SSE ⇄ Go server (single binary) ⇄ stdio/PTY ⇄ an
agent CLI (Claude, Codex, OpenCode, or Antigravity where supported). No other process is required at
runtime — the messaging MCP server and embedded UI live inside the Go binary (D3).

**R2 — The server binds `127.0.0.1` only, and fails closed otherwise.** `BindHost` is the hard-coded constant `127.0.0.1` (`internal/server/bind.go`); `LocalAddr` validates the port range and `assertLoopback` refuses any non-loopback listener address at runtime. Binding `0.0.0.0` is prohibited. The loopback bind is a network-reachability limit, **not** a security boundary — that model is TS-05.

**R3 — Package/boundary map.** Each package owns one seam; cross-package calls go through the owner, never around it:

| Package | Owns |
|---|---|
| `internal/server` | HTTP surface, launch/resume/switch composition, hook ingest, SSE fan-out, MCP registration wiring, activation execution/reconciliation |
| `internal/runtime` | Process lifecycle: the `Runtime` interface, chat (ACP) + terminal (PTY) implementations, the interface-keyed `Registry`, permission/cancel races |
| `internal/state` | `state.db` — sole SQLite writer: identity, running registry, live status, messages, activations, session/transcript metadata, pipeline run state |
| `internal/index` | FTS5 full-text index over transcript content; in-memory accumulators feeding replace-style writes |
| `internal/bus` | In-process pub/sub bus backing SSE; snapshot+subscribe atomicity |
| `internal/config` | Plain-JSON config store under `~/.chuck`, atomic writes, slug validation, layout/dir modes, pipeline templates |
| `internal/configsource` | Phase 7 federation: Claude/Codex native-config discovery, binding, effective view |
| `internal/messaging` | In-process agent-facing MCP gateway and token→agent registry; handlers delegate messaging and TS-09 pipeline result/proposal semantics to their owning services |
| `internal/contextref` | Canonical context-reference identity, typed source resolution/rendering, direct-grant authorization, and bounded reads; no artifact payload store or scheduler |
| `internal/pipeline` | Template validation, durable sequential run state machine, transition reconciliation, stage-result and Chucky proposal services |
| `internal/backend` | Backend/model adapter contracts, env layering, credential checks (`credcheck`) |
| `internal/archive` | Session archive queries + FTS-backed search |
| `internal/transcript` | Append-only normalized Chuck transcript reader/writer; tolerant reads of session artifacts |
| `internal/cli` | Cobra CLI: `dashboard start/open`, pidfile, reindex |
| `ui/src` | React 18 + Vite SPA (Zustand, React Query, Radix, xterm); consumes REST + SSE only |

**R4 — The `Runtime` abstraction is interface-keyed dispatch.** The server programs against a single `Runtime` interface (`internal/runtime/runtime.go`) with methods `Start`, `SendPrompt`, `Cancel`, `Stop`, `Resume`, `StartActivation`, `Permission`, `Subscribe`. Two implementations exist: **chat** (ACP JSON-RPC/NDJSON over stdio) and **terminal** (PTY-backed). The `Registry` dispatches every agent by `agent.interface` (`byIface["chat"]` / `byIface["terminal"]`, `internal/runtime/registry.go`). Both implementations wrap the **same** CLI under the **same** stable identity — that is what makes interface/backend/model switching non-destructive (D4).

**R5 — Source-of-truth rules, split by writer (D1).**
- **Config = plain JSON files** under `~/.chuck` (`roles/`, `projects/`, `pipelines/`, `backends.json`, `config.json`, `layout.json`, `config-sources.json`). Hand-editable, git-friendly, single-writer, low-volume.
- **State = SQLite `state.db`, server-sole-writer.** Nothing else opens the DB for writing. This is what makes SQLite safe here (no multi-process write contention) and authoritative (no derived-index drift). Enabled by the hook-over-HTTP channel (R8) so only the server touches the DB.
- **Transcripts = Chuck normalized log plus provider artifacts.** The chat runtime appends
  normalized events to `sessions/{id}/transcript.ndjson`; provider-owned session/history artifacts
  may coexist. Chuck indexes the normalized log into FTS5 (`internal/index`, `internal/transcript`).
  Runtime does not retain a second full-history event collection or expose a
  full-history read API. It retains committed notices only for generation-local duplicate-notice
  prevention; history reads use the normalized log. Live publication and sequence bookkeeping
  continue for every committed event, including fork prefixes (which are not published live).
- **Federation authority is one-way (D1 Phase-7 refinement).** For a bound Claude/Codex backend, the native user/project files remain authoritative; Chuck stores only a `config-sources.json` binding plus explicit overrides and derives a redacted effective view. A mirror is disposable cache, never a second authority; only a future explicit detached import makes Chuck authoritative.

**R6 — Config composition happens at launch, through one shared helper.** `project.cwd` + `project.context_prompt` + `role.system_prompt` + backend/model + resolved `skip_permissions`/`add_dirs`/env compose into a `LaunchSpec`. Launch, resume, and switch each build a `LaunchSpec` and MUST route through the shared composition helpers rather than hand-rolling a subset: `composeLaunch` (launch), `composeResumeSpec` (resume), `composeSwitchSpec` (switch), plus the field resolvers `resolveSkip`, `expandAddDirs`, `composeEnv`, and the single `teardownAgentRegistration` cleanup (all `internal/server/launch.go`, with resume/switch in their own files). Edits to config affect **future** launches only; a launched agent's composed spec is frozen into its `sessions` snapshot.

**R7 — Stable identity is separate from ephemeral session identity.** An existing `agent_id`
(e.g. `a_8f3c12`) survives resume and backend/interface/model swaps; clone creates a different
identity. `session_id` is the CLI-assigned ephemeral runtime id and changes on (re)launch. Every
switch re-launches on the same `agent_id`; `running` maps it to current pid/session/tty.

**R8 — Event flow: producer → server → `state.db` → SSE; reconciliation is fallback only.** Status producers are (a) lifecycle hooks that `POST /api/hook` with a per-launch token, and (b) the chat runtime deriving status from the ACP stream. The server applies every change to `state.db` and emits an SSE event over the `internal/bus`. SSE event types include `state_update`, `new_message`, `pipeline_update`, `notification`, and `ping`. The reconciliation watcher over `sessions/` (`internal/server/reconcile.go`) repairs missed projections from Chuck's own normalized `runtime.Event` NDJSON log; provider-native transcript formats are not compatible reconciliation inputs. It is not the primary status channel and must not stomp in-vocabulary status fields (INV §1, §8). Its periodic fallback sweep reads only the transcripts of agents whose correction could apply (a running row and a status older than the stale window); stopped and archived retained history is not replayed each interval (INV §16).

**R9 — The composition seam is shared-helper-only (binding rule).** Launch, resume, and switch are the seam where config, runtime, state, hooks, and MCP registration compose. Any field or cleanup step added to one path must be added to all three, via the shared helpers of R6 — never as an inline subset. This rule is the mechanical form of INV §2 and is enforced by review, not by the compiler.

**R11 — Pipeline orchestration stays inside the existing process and lifecycle seams.**
The server constructs one `internal/pipeline` manager over the config/state stores and registry, fans
persisted normalized turn boundaries and generation-scoped exits into it, and starts its bounded
reconciler with the other server loops. Manual HTTP and pipeline launches/resumes/stops share
server-owned lifecycle services; the pipeline manager does not call local HTTP or construct a
partial `LaunchSpec`. TS-09 owns its state machine and data contracts.

**R12 — Effort resolution is one helper on the shared composition seam.** A single
`resolveEffort` joins `resolveSkip`/`expandAddDirs`/`composeEnv` in `internal/server/launch.go` and
is the only place that applies FS-09.R41's precedence (explicit → bound-source override → the
model's `default_effort` → empty, meaning "send nothing"). Launch, a fresh-source resume, switch
target defaulting, and pipeline launch use it; ordinary resume/switch re-apply the frozen resolved
value rather than resolving the catalog again. The resolved value travels as one `Effort` field on
`LaunchSpec`, so a path that forgets it loses effort entirely rather than resolving it differently —
the R9 rule applied to a new field.
Catalog-level capability (which levels a model declares, and whether a level is valid for it) stays
in `internal/config` beside the existing backend/model validator. Its backend capability check
derives from the selected adapter's `EffortDelivery` contract rather than a second type allowlist,
so the pipeline manager and HTTP handlers share one authority rather than each checking the catalog
themselves.

**R28 — Fast mode reuses the composition seam but splits requested from
applied.** A single `resolveFast` joins `resolveEffort` on the shared composition seam in
`internal/server/launch.go` and is the only place that applies FS-09.R54's precedence, which is
short by design: explicit request, else off. There is no bound-source override and no model default
to consult, so unlike `resolveEffort` it needs no federation argument. The requested value travels as
one `Fast` field on `LaunchSpec`, so a path that forgets it loses fast mode entirely rather than
resolving it differently (R9, and the R12 rule applied to a new field). Catalog-level capability —
whether a model declares fast mode at all — stays in `internal/config` beside the effort validator,
and its backend capability check derives from the adapter's fast-delivery contract rather than a
second type allowlist, so HTTP handlers, the task creation path, and the pipeline manager share one
authority (R12's rule, INV §2).

What differs from every other `LaunchSpec` field is that the resolved request is **not** what gets
persisted as identity. `LaunchSpec.Fast` is the request; the runtime reports back what it actually
applied (TS-04.R45), and only that value is written to the agent and session rows (TS-02.R30). The
composition seam therefore ends at the runtime boundary rather than at persistence, and no
persistence path may read `LaunchSpec.Fast` — the structural form of INV §3. Ordinary resume and
switch re-apply the agent's stored **applied** value rather than re-resolving a request that no
longer exists, which is also what keeps a switch from silently dropping a toggle the person made
mid-session (FS-09.R56, INV §1).

`LaunchSpec.ModelID` gains the same delivery split for `codex-acp` only: its model stops travelling
as a session-creation parameter the pinned adapter never reads and is applied through the shared
post-session helper instead (TS-04.R47, FS-09.R58). The composition seam is unchanged — the same
resolved model, resolved the same way — so this is a delivery change inside the runtime boundary, not
a second selection path. `claude-acp` keeps its existing metadata delivery, so the `model[effort]`
accessor loses its only caller and is removed rather than left as a no-op a future adapter could
re-enable by accident (INV §10).

**R29 — Queueing is an opt-in caller capability, never a property of
`SendPrompt`.** `SendPrompt` is shared by five callers: the person's chat prompt handler, the
annotation delivery path, the task dispatcher, and two pipeline-lifecycle transitions. Three of those
consume `ErrTurnInFlight` as arbitration — the dispatcher and pipeline paths pause work on it — so
adding a queue inside `SendPrompt` would silently let a pipeline run past the gate that paused it.
`SendPrompt` therefore keeps its exact fail-closed contract, and holding is a **separate runtime
entry point** that only the person's chat prompt handler calls (FS-03.R48). Annotation delivery keeps
`SendPrompt`, because it is a batch handoff rather than a conversational follow-up and its refusal is
already surfaced to the person.

The hold is per-agent live runtime state of at most one message, so it is bounded by construction
(INV §16) and dies with the agent's registration under the existing generation-scoped teardown
(INV §4) — nothing to persist, nothing to reap. Deciding between "send now" and "hold" is a
check-then-act over the same `turnActive` flag the turn gate reads, so it takes that flag's lock and
resolves in one critical section; a hold that raced a `turn_end` would otherwise sit until the next
turn or double-send (INV §5, the class `internal/runtime` concurrency already pays for). Release is
driven from the single place that already ends a turn, so cancel and normal completion cannot grow
divergent delivery paths (INV §2), and a stop or crash releases the hold through the same teardown
rather than a second cleanup (INV §4). A completed turn transfers its gate directly to an
already-held successor before publishing completion, so a newer submission cannot overtake the
queued message. A read-only runtime snapshot exposes the hold and its acceptance sequence for
browser rehydration without persisting it; a dashboard restart still clears the live field.

**R30 — Every turn reached through Steer has one Chuck owner.** An
injected message remains under the current ordinary `session/prompt` turn gate. When steering finds
no active provider turn, the adapter's no-consumption `promptRequired` outcome enters the same
ordinary prompt path with the unchanged message; the runtime claims the gate before resubmitting and
releases it through the existing terminal path. No detached provider request, second completion
path, or retry of `startedNewTurn` is permitted, so Send holding, Cancel, status, and terminal-event
ownership stay in the existing runtime seam (FS-03.R56, TS-04.R51; INV §2, §5, §11, §17).

**R13.** Archive/restore is one server-owned lifecycle service, not an HTTP handler
calling another handler or a UI-side sequence of Stop and config writes. One server-owned transition
gate serializes archive/restore per project and per agent. Every path that can start a process —
launch, clone, resume, switch-runtime, pipeline start/Continue/Retry/recovery, and builder launch —
acquires a shared project start lease and holds it through running-row registration or rollback.
Project archive acquires the exclusive `archiving` claim before stopping anything, waits for existing
start leases, blocks new ones, and holds the claim through the agent-flag/project-config commit or its
compensation; individual agent archive takes the corresponding exclusive agent claim against Resume.
The service invokes ordinary runtime/pipeline stop paths; delegates durable agent flags only to
`internal/state`; delegates project JSON reads/writes only to `internal/config`; and publishes the
resulting full agent state through the existing bus. This is the atomic-claim boundary required by
INV §5, not a check of `project.archived` followed later by process registration.

**R14 — Native model autosync is one bounded startup import into the Chuck
catalog.** After seeding and before the server starts, `internal/config` reads the validated
`backends.json` snapshot once, detects which provider types opted in, invokes only those providers'
pure local catalog readers, merges every successful candidate set in memory through one shared
add-only helper, and publishes all additions through at most one ordinary atomic `backends.json`
rewrite. A provider reader never writes its native source, starts a provider process, reads
credentials or private account caches, or uses the network; one missing, malformed, or incompatible
source contributes no candidates without suppressing another provider's valid additions. The Claude
reader decodes only `model`, `availableModels`, and the array-or-legacy-string `fallbackModel` from
the fixed user-level settings path, rejects a wrong shape before returning any candidate, and never
logs or returns unrelated source content. Candidate validation reuses the same provider-model-string
rule as backend PUT validation. Existing model entries and defaults win; imported entries become
ordinary user-owned Chuck configuration and are not retracted when the native source changes.
This path does not use federation bindings, project precedence, previews, watches, provenance, or
effective generations. It adds no API, config version, cache, sidecar, SQLite state, or migration.

**R15 — Dashboard process logging has one durable sink.** After the Chuck home exists and before
startup work that can emit diagnostics, `internal/cli` configures the dashboard's structured logger
and the process-wide `slog` default to append to `$CHUCK_HOME/dashboard.log`. A foreground process
uses a multi-writer to retain interactive stderr output; a detached child writes only to stderr
because its parent redirects that stream to the same file. This preserves one copy of each record
and brings package-level `slog` calls under the configured level and format. The file obeys TS-05.R7
and INV §14; this requirement does not authorize persistence of raw provider or terminal output.

**R16 — Wake-on-message is the resume seam, not a fourth path, behind one exclusive
claim.** FS-01.R33's wake is one server-owned helper that wraps the exact resume flow
`POST /resume` uses — the same wakeability gates, `composeResumeSpec` composition, and failure
teardown — and the prompt route (TS-03.R25), the messaging wake path (TS-04.R26), **and the
explicit resume handler itself** all route through that helper. No wake caller composes its own
resume subset (R6/R9). The helper takes one **exclusive per-agent resume claim** (atomic
check-then-act, INV §5) *before any registration side effect* — hook-token minting, MCP
registration, hook-settings composition — and releases it only after the registry resume settles;
the registry's nil-sentinel remains the inner guard. This is required because the existing
`acquireAgentStart` lease is counting, not exclusive, and the agent-keyed registration
(`rememberHookToken`, `registerMessagingMCP`, `teardownAgentRegistration`) means a second
concurrent composer would replace the winner's artifacts and the loser's teardown would then revoke
them (INV §4). A losing concurrent waker therefore returns the existing conflict outcome without
composing or tearing down anything, and the winner's hook token, MCP registration, and
hook-settings file remain intact and in use.

**Stop takes the same claim**, making start and stop one exclusive lifecycle transition per agent
(FS-01.R34). `Registry.Stop` reads an in-progress resume's nil sentinel as `ErrNoHandle`, which is
indistinguishable from "this agent is not running", so an unclaimed Stop landing inside a wake took
the idempotent already-stopped path — reaping and running `teardownAgentRegistration` on the
artifacts the live resume had just minted — and answered success while that resume continued.
A Stop that loses the claim returns the same conflict a losing resume returns. **Shutdown quiesces
this claim**: it closes the gate to new transitions and waits for the in-flight ones before
snapshotting and clearing the registry, because an activation resumes its recipient from a detached
goroutine and the runtime's durable running/status rows are written before it joins the registry —
a snapshot inside that window walked past the agent and let the resume register a live orphan into
an already-cleared registry (INV §4/§9). Because the claim is
the only thing standing between a stop and a live resume's registration, **every** stopping verb runs
one shared server-side stop-and-teardown helper rather than its own spelling of stop + cleanup
(INV §2): the Stop route and project group Stop (FS-02.R75) both call it, since a second unclaimed stop
path reintroduces the identical defect through a different door.

**Every lifecycle transition that starts, stops, or resumes an agent's registration takes this one
claim**, not only explicit resume/wake and Stop: runtime switch's stop→resume window
(`handleSwitchRuntime`) and ordinary task-dispatch launch/resume/stop all take it before any
registration side effect and hold it
across the whole transition. Bulk project group actions (`groupAction`) first reserve every member's
claim, then stops and cleans them up in parallel; if one member is busy it releases its reservations
and returns conflict before stopping any member. Because wake-on-message makes a stopped agent's transient window
wakeable and `acquireSwitch`/`acquireAgentStart` are switch-scoped or counting (not mutually
exclusive with a resume), these paths were otherwise reachable by a concurrent wake or explicit
resume/stop that minted a second registration whose teardown then revoked the winner's
token/MCP/hook-settings (INV §4). Agent and group **archive** reserve the archive gate before
the lifecycle claim (TS-03.R58); project archive's exclusion remains sufficient because
`beginProjectArchive` blocks new starts and waits for admitted transitions before its snapshot.

**R17 — Chat drafts stay in one bounded browser-local seam.** One feature-local UI module
owns a single `localStorage` record containing non-empty draft text and last-edited timestamps keyed
by `agent_id`; the composer reads and writes that module directly rather than adding server state,
an API, a database/config field, or a global synchronization path. Each write and rehydration keeps
only the 20 most recently edited entries, ignores malformed stored data by starting empty, and
treats unavailable or full browser storage as a persistence failure only: the live composer remains
usable and Send behavior is unchanged. The composer discards its stored entry only after an accepted
prompt or an explicit empty value, and the existing SSE `state_update.removed` branch discards it on
agent deletion beside the annotation tray cleanup. Archive, stop, resume, runtime switch, and
transcript events do not clear or copy the draft. This is the browser-local boundary discipline of
INV §1 without a timer, expiry service, server cleanup, migration, or second source of chat truth.

**R18 — Control, context/artifact, and conversation are separate architectural
planes.** Control facts are typed state owned by `internal/state` and domain services; they advance
through transactions, claims, lifecycle events, and bounded reconciliation rather than prose
protocols between models. Context/artifact payloads remain in their existing authoritative stores
and cross a boundary through an explicit bounded read or reference. A model conversation receives
only a user instruction, an intentional assignment/continuation, or an explicit activation for work
that needs reasoning. SSE and in-process channels may announce that state changed, but
they are lossy accelerators and never replace the durable authority or carry rich context by
default.

**R19 — Activation is one small control-plane primitive.** `internal/state` owns a
payload-free activation record with a stable id, stable target `agent_id`, closed code-owned kind,
state, claim token, and operational timestamps. It represents an opportunity to initiate work; it
does not define universal coalescing, retry, successful-start, or completion semantics. Those belong
to the source domain. `mail` was the initial kind, and FS-06 owns its deliberately at-most-once
policy. The closed registry also includes `dependency` plus quota-only `quota_continue` and
`quota_think_tank` kinds; FS-16/TS-10 and FS-01/TS-10 own their source identity and recovery rules.
The record contains no message body, prompt, transcript excerpt, context
reference, dependency, assignment, retry policy, or arbitrary metadata; adding a kind requires an
owning FS requirement, an explicit server handler, and a declared source identity/coalescing/retry
contract. There is no generic activation CRUD API, UI, graph, plug-in registry, or workflow DSL.
The initial mail schema and policy are not declared sufficient for other activation kinds. The
quota kinds were added 2026-10-11 in `internal/state/activations.go` and
`internal/runtime/activation_kinds.go`; dispatch and source-specific admission remain in
`internal/server/quota_dispatch.go` and the owner services.

**R20 — Source fact and activation commit together; execution is a separate
service.** A state-owned transaction first commits the authoritative domain mutation and the
activation signal appropriate to that domain. Agent and reserved-user mail use one transaction for
message insert plus a mail-specific rule that permits at most one pending `mail` activation per
agent. The post-commit in-process signal only wakes the server-owned activation executor; a bounded
sweep and startup recovery discover the same durable pending rows. **Bounded is a fixed number, both
ways**: one sweep reads at most a fixed batch of pending rows, oldest first, and admits an activation
only while the count in flight is under the same fixed bound. The bound spans sweeps rather than
resetting per tick, because an activation that wakes a stopped recipient starts a process and
outlives the tick. A row the sweep does not admit is not read, claimed, or modified, so the backlog
drains over later sweeps in age order instead of launching every backlogged recipient at once. **Startup recovery failing is
fatal to startup**, because the executor lists only `pending` rows: a claimed pre-attempt row that
recovery could not release is invisible for the life of that process and its source work never runs
(INV §9/§15). The executor dispatches by closed
kind and lets the kind handler check source availability/eligibility and apply its transition policy;
it does not impose mail's coalescing or replay rule on every kind. For `mail`, the handler claims
with a unique token, performs no external effect until that claim is durably marked attempted,
releases or recovers stale pre-attempt claims, and never replays an attempted row. The executor
publishes no activation SSE/history surface; mail's existing unread state remains the user-facing
projection.

**R21 — Activation uses the runtime and lifecycle seams without reopening their
races.** The runtime activation operation is agent-id-keyed,
kind-aware activation operation with an atomic turn-start gate. For an already-running chat
agent, the runtime rechecks idle/no-active-turn, holds the turn gate while the server durably marks
the kind-owned pre-side-effect transition, commits the ordinary budget/status turn state, and only
then issues the provider instruction. If another turn wins, no external effect occurs and the kind
handler decides how its claim remains actionable. The executor also **defers to an in-flight
exclusive lifecycle transition** rather than racing it: a stage launch/continue composes its first
durable assignment inside R16's claim while the runtime is already registered and idle, so an
activation starting in that window won the turn gate and failed the transition's own prompt.
The deferral is decided by **taking R16's claim across the turn start**, for a running recipient as
well as a stopped one; a non-claiming read of it is at most a fast path, because it cannot order a
transition that claims after the read. Deferring is free because the opportunity is durable, and
losing the claim is pre-attempt. Ordinary status/turn state commits before the
provider frame, and a failure to commit it releases the turn gate and surfaces rather than prompting
the model behind an `idle` record (INV §15). For a stopped mail recipient, the executor takes
TS-01.R16's exclusive lifecycle claim, applies FS-06's attempted transition immediately before the
first resume side effect after all fallible, side-effect-free resume validation, and routes through
the same claimed resume/composition path; after a
successful resume it starts the activation before releasing that transition. Lifecycle-claim loss
is pre-attempt and returns mail to pending. Once a mail wake or provider side effect has been
attempted, failure, cancellation, crash, or restart can omit that mail turn but cannot repeat it.
This is FS-06's policy, not a default for future tasks: a future dependency-backed activation may
remain actionable until its owning durable task/attempt records a successful start. A fixed
kind-specific instruction is the only activation data sent to the provider, and it is not appended
as a user-authored Chuck transcript event.

**R22 — Context references are one in-process context-plane
service.** `internal/contextref` owns canonicalization of typed immutable source locators, source
validation, bounded source composition, direct-grant authorization, and personal direct-share
projection. It delegates durable rows to `internal/state`, transcript reads and normalized-event
projection to `internal/transcript`, pipeline-attempt reads to the existing pipeline/state
authority, recipient resolution to one context-specific durable chat-agent directory, and agent-facing transport to
`internal/messaging`. It stores no copied source payload and calls no runtime prompt, activation,
mail, lifecycle, SSE, or local HTTP path. The server constructs one service and supplies it to the
existing MCP server; there is no context daemon, second database writer, generic artifact store,
provider-specific reader, or workflow engine.

`internal/transcript.ProjectEvent` is the one Go seam that decodes a `runtime.Event` into typed,
presentation-neutral text parts and an explicit disposition. The existing indexer derives its
search bag from that projection, while the context renderer adds readable role/type framing and
folds adjacent assistant deltas from the same projection. The backend-switch primer also streams
through the transcript reader and frames this projection, retaining at most six bounded recent
turns, one bounded current turn, and a bounded rolling older excerpt; it prioritizes newest text
before older context and preserves UTF-8 boundaries. Each retained text is at most four times the
configured heuristic token budget in bytes (32,000 bytes at the default); the reader separately
caps each physical record at 8 MiB. None owns another event decoding switch.
`runtime.AllEventTypes` is the closed registry used by a table-driven projection test, so every
current normalized `runtime.Ev*` is classified as rendered or deliberately metadata-only and an
unknown type produces an explicit bounded marker rather than disappearing. The browser keeps its
separate UI-object projection because it is a different-language presentation artifact, but its
live and replay paths continue to share the existing `appendRenderedEvent` reducer. This is the
cross-consumer boundary required by INV §2, not an attempt to make search text, pull-context prose,
and chat bubbles identical.

The transcript reader also exposes an additive skipped-record diagnostic to the context path while
preserving the existing tolerant reader behavior for current callers. If a physical NDJSON record
exceeds the reader's 8 MiB safety limit inside the selected turn/span, context composition emits one
bounded omission marker at that record's stream position and continues; it never returns a clean
page that silently implies the oversized record was rendered.

The context recipient directory reuses the shared address-matching helper but not FS-06's
mail-addressable/wake-candidate query: it contains non-archived durable chat identities whether
running or stopped, and pipeline association is irrelevant because a grant starts no process. This
separate query is one state snapshot and one code-owned predicate so context sharing cannot inherit
mail retry/lifecycle policy by accident (INV §2/§5).

**R23 — Reference, authorization, attachment, and personal state
remain separate.** A canonical reference is keyed only by its immutable source locator. Direct
grants authorize an agent and own grant-specific presentation; personal hidden/visible preference
affects only the recipient's ad-hoc list. A future work domain owns its own attachment and durable
participant membership and presents attached reference ids through that work's API. It may ask the
context service to validate/read a reference for a participant, but it must not encode work ids,
assignees, labels, task state, or read state into reference identity, synthesize direct grants, or
make the global direct-share list the assignment-discovery protocol. Terminal work state alone does
not revoke participant access; reassignment or explicit participant removal is the owning work
domain's authorization transition.

- **R24** — **`dependency` is the second activation kind, and it declares its own
  contract.** The activation record gains a nullable stable source work id so a kind may name the
  durable work it belongs to, as R19 and TS-02.R23 anticipated; `mail` leaves it empty and its
  one-pending-row-per-agent index is unchanged. The `dependency` kind sets it to its owning task id,
  keys uniqueness on `(agent_id, source_id)`, and takes the retry policy R21 already reserved for it:
  it remains actionable until its owning task records a confirmed start, rather than mail's
  at-most-once retirement. The record still carries no instruction, prompt, arm set, context
  reference, or retry counter. The task domain that owns it is the "future work domain" of R23: it
  owns its own attachment and assignee membership, presents attached reference ids through its own
  API, and never encodes task ids or assignees into context-reference identity. The shipped turn-end
  dispatch invokes one hard-coded consumer; it becomes a generation-scoped subscriber fan-out shared
  by the pipeline and task domains rather than gaining a second dispatch path (INV §2, TS-10.R19).
  See TS-10.

- **R25 (planned) — Internal actions become one in-process server capability with a thin packaged
  client only after FS-17.R20 passes.** The server remains the sole domain writer and owns one
  provider-neutral action registry; a reviewed narrowly scoped adapter exposes it only to
  generation-authenticated chat launches, and the
  running `chuck` executable is the client. Runtime composition adds the client path, reviewed
  transport parameters, credential, and short discovery prompt once for every chat lifecycle, alongside the optional
  knowledge overlay but outside frozen session configuration. No daemon, provider-specific action
  implementation, second domain service, or data migration is introduced. When this ships,
  `LaunchSpec` and runtime adapters stop carrying Chuck's internal MCP registration while
  provider-owned MCP configuration remains outside this boundary (FS-17.R13–R20, TS-04.R32–R40).
  Until the gate passes, the shipped internal MCP composition remains unchanged.


- **R26 — Worktree checkout resolution joins the composition seam as one shared step.**
  The launch, resume, and switch composers all call the single `ensureWorktreeCheckout` helper
  (TS-12.R4) before any process start, replacing the two inline cwd stat checks. Both pipeline
  start paths inherit it through those composers; pipeline stage *validation* keeps its own
  read-only check and never calls the mutating helper (TS-12.R4's 2026-09-02 correction). The
  frozen-snapshot rule is unchanged: resume/switch keep `snap.Cwd`; the helper only re-materializes
  a missing owned checkout at that recorded path. No path grows a private variant of this step
  (R9, INV §2).

- **R27 — The approval-exemption set is a runtime parameter, not frozen launch
  config.** The composed set of Chuck-owned tool identities (TS-04.R41) travels on the same
  process-parameter overlay the embedded-knowledge parameters use (TS-11.R4–R5): it is applied by
  the one shared overlay helper that launch, resume, switch, wake, terminal, and pipeline stage
  start all pass through, and it is deliberately invisible to `runtimeMeta`'s frozen `sessions`
  snapshot. R6's frozen-composition rule is unaffected and is the reason for this placement — the
  set is derived from Chuck's own code rather than from a person's configuration, so freezing it
  would make an agent launched before an upgrade keep prompting for actions the current build
  exempts, with no way to correct it short of a new agent. No path composes its own variant of the
  set (R9, INV §2).

**R31 — Inline mail uses one shared turn preparation and settlement seam.** (shipped 2026-09-13)
For FS-06.R30–R36, `runPromptTurn` and `StartActivation` use the same state-owned mail batch
preparation after claiming the existing turn gate and before `session/prompt`. Initial user prompts,
held follow-ups, task assignments/continuations and waking-mail turns all join this seam. Preserve
the original objective and its author; append an explicitly attributed peer-mail section, never
save it into launch configuration or emit it as user-authored text. Deferred arrivals during a turn
are not steering inputs. Starting/resuming a process without a reasoning turn does not consume mail.
Reset the existing turn budget exactly once, reserve the bounded inline batch and persist its ids
and inbound charge before provider I/O. Failure to prepare or persist aborts the prompt with the
ordinary surfaced error, releases its turn gate and leaves messages unread. This does not invent
an extra activation retry or change task-owned assignment redelivery.

**R32 — Provider completion confirms inline delivery; uncertainty preserves mail.** (shipped 2026-09-13)
Use a structurally valid successful `session/prompt` response with a recognized non-cancelled
stop reason as the confirmation boundary. Successful dispatch, streaming output, an idle status,
process existence, or selecting messages is insufficient. Before releasing/transferring the turn
gate or starting a held successor, commit read/read_at for that turn's selected ids under TS-02.R34.
Validate the raw result for this receipt decision; the existing `mapPromptResult` fallback to
end_turn for malformed data is not evidence of delivery and need not change ordinary turn mapping.
Delivery means supplied input, not comprehension or task success. An RPC error, cancellation,
malformed result, transport loss, crash or failed confirmation commit leaves unconfirmed mail unread;
an explicit mailbox read already committed during the turn stays read. A later independently
authorized turn may include the same stable message ids again. No acknowledgement tool call, new
delivery worker or deferred-mail replay wake is added. A failed settlement is surfaced and must not
prevent ordinary turn cleanup; generation-checked state prevents late callbacks changing a new turn.

**R33 — Waking opportunities and durable inbox contents have separate lifetimes.** (shipped 2026-09-13)
Only waking sends coalesce the existing mail activation in the message-insert transaction; deferred
sends insert mail without activating, scheduling a continuation or satisfying a task wait. Preserve
the existing pre-effect attempted boundary and at-most-once activation policy. Uncertain content
redelivery does not re-arm an attempted activation. Recheck for unread waking source mail under the
turn gate before attempting a running recipient's mail turn; retire a stale opportunity without a
prompt when no waking mail remains. Recheck after a stopped recipient resumes as well. Another
authorized turn may already have consumed its mail. Deferred backlog can never keep an opportunity
alive. A new waking send may coalesce a fresh opportunity under existing rules. Retain lifecycle,
project, ownership and budget gates; waiting assignees route waking requests through TS-10.R29.

**R35 — Native session capabilities extend `Runtime`, never bypass it.** The runtime
package owns one provider-independent `SessionCapabilities` value and normalized operations for
`Fork` and `StopBackgroundTask`. Capabilities are populated only from the live ACP initialize
response, frozen onto the session snapshot for stopped-session affordances, and revalidated by the
new peer before an operation proceeds; no server, persistence or UI branch infers them from
`backend == "codex-acp"` or an adapter version. Chat implements the advertised operations and the
terminal runtime returns the ordinary unsupported result. The registry remains the sole dispatcher,
so launch, resume, switch, clone, wake and rollback never reach a Codex app-server client directly.
Image input preserves three snapshot states: advertised true, advertised false, and unknown when
an older snapshot has no boolean image advertisement. Unknown is not a client-side refusal;
Send may wake the agent and the fresh runtime must revalidate before consuming the image.

Normalized durable events gain optional `activity_id` and `parent_activity_id` scope plus bounded
activity/background-task lifecycle payloads. Root events omit both fields. Child assistant, tool,
diff and permission events reuse their existing payloads with scope attached rather than creating a
parallel transcript vocabulary. Every child tool call receives a Chuck-normalized composite
`tool_call_id` scoped by activity; only Runtime retains the provider's raw id and maps the normalized
id back when answering permission or task control. Root ids remain unchanged for API compatibility,
so the one pending-permission map cannot cross-resolve equal raw ids from sibling sessions
(INV §5/§11). Reasoning uses a separate live-only runtime notification that has a
generation, activity scope and span id but no durable transcript sequence; it therefore cannot make
SSE gap recovery request a sequence that will never exist. One mapper owns live and replayed ACP
child/task conversion (INV §1/§2/§11).

Clone is one exclusive lifecycle operation over the source and target. The server claims the source
at its last completed durable turn, prepares the target's rewritten transcript prefix, asks the
runtime to fork the native session, and publishes the target identity/running registration only
after the fork and local session commit both succeed. Failure removes the prepared prefix and tears
down the target generation; a forked provider session that exists when local commit fails is deleted
best-effort through the same ACP session owner before the error returns (INV §4/§5/§15). Native
background processes never transfer; copied open task state is terminally fenced at the clone
boundary.

**R36 (shipped 2026-09-29) — Adapter launch support has one owner and remains separate from session
capabilities.** `internal/backend` owns a typed `LaunchSupport` value with `Available`, `Effort`
and `Fast` booleans for a backend type and interface. Each registered adapter explicitly declares
which of the existing `chat` and `terminal` interfaces it implements. One pure helper derives effort
from that interface's `EffortDelivery` and fast from the existing chat `SessionConfigIDs` delivery
contract; an unavailable or unknown interface/type yields all false. A hook map, executable probe,
model name or version is not evidence of interface support. Preserve FS-09.R13/R39/R52's matrix.
This adds no runtime registry, provider probe, callback framework or dependency from `backend`
into `config`, `runtime` or `server`.

The shared server Terminal gate used by launch/resume/switch delegates to this owner, preserving
existing errors and pre-spawn refusal. Existing adapter support helpers derive from the same value:
catalog effort support means effort on any available interface, and catalog fast support means
chat fast support. `config.Model` and the shared model validators continue to own declared values;
do not create a second model-capability record or change frozen session settings. New Agent and
Settings consume TS-03.R47's read projection; the dashboard Switch runtime dialog consumes its
Terminal support too, removing all callers of the browser's provider-based Terminal rule.
Settings support refresh is separate from draft initialization: a refetch may update affordances
but cannot reseed or truncate an unsaved catalog (FS-09.R62).

This static integration support neither supersedes live ACP advertisements and R35's native session
capabilities nor authorizes an action. Preserve fast/steering availability, clone eligibility,
host-owned queued sends, permission policy, native resume/history-primer decisions and pipeline
replacement validation. Provider-specific discovery, wire encoding, profile preparation and
credentials stay at their existing specialized boundaries. No database/config migration, catalog
auto-rewrite or new upstream capability is part of this requirement. FS-09.A30–A32 verify the
projection and consumers; existing protocol-schema and ordered session-configuration tests remain
the protection for the unchanged runtime boundary.

**R37** — Think Tanks use TS-14's server-owned service over `internal/state`, the existing
launch/resume/lifecycle helpers, and a third registered activation kind, `think_tank`. The service
owns room progression; normal runtimes own independent provider sessions. Extend shared turn
ownership/completion and guarded source actions rather than adding a second launch path, runtime,
event watcher or generic orchestration framework. Published room entries are canonical group
history; each normal provider transcript remains canonical for that individual session.

**R38 — Operator CLI is a client of the existing control plane.** FS-22 adds
Cobra operation families inside `internal/cli`, using TS-03.R64–R69's shared REST/SSE client.
The client reads existing local config only to discover the dashboard port; operational reads and
mutations go through server-owned APIs, never direct SQLite/config/transcript writes, provider
process calls or a second runtime/scheduler. Existing offline maintenance, auth and dashboard
commands retain their separately specified behavior. Human transcript text uses
`transcript.ProjectEvent`; machine mode preserves original normalized events and additive fields.
Reuse server validation, composition, ownership, lifecycle claims and receipt seams rather than
reimplementing them in command handlers. No direct-action/MCP migration work is included.

**R39 — One registry-owned conversation journal serializes history.** Extend the
existing runtime persistence seam with one ref-counted owner per stable agent ID, shared by chat,
terminal and server-side inactive append. It owns the writer, next sequence and generation attachment
for every normalized event, marker, annotation and notice. An inactive operation opens, commits
and closes under the journal lock and is refused while any generation's writer is attached, so it is
atomic against a resume's attach without joining a lifecycle claim; active producers supply the
captured generation.
No server handler opens an independent writer for the same conversation. Attach/detach/close is
generation-fenced and returns required-sync errors. Reclaim/close only after inactive appends,
fork-prefix transactions and generation attachments release their references. The owner supports
non-live fork-prefix creation and discards the new prefix on failed fork.

A commit serializes sequence allocation, canonical append/required sync and ordered publication to
the existing per-agent `Hub.Publish` and `eventBus.PublishRuntimeEvent` adapters. This closed list
may take its own bus locks but cannot wait on subscribers or call controllers/runtime state.
No provider call, controller callback or general sink may hold the journal or agent-state mutex.
Capture runtime scope and release `as.mu` before entering the journal; post-commit bookkeeping
may take `as.mu` under the journal, never the reverse. Preserve existing required-sync fences;
do not add an fsync to every streaming delta.
Index projection failure is separately repairable and cannot change whether the log accepted the
event. Failed/uncertain appends do not enter retained notices or live history; allocated sequence
identities are not reused within that owner. Restart recovers from the canonical complete tail.

Split history publication from a typed runtime/control observation carrying generation, turn,
provider terminal reason and canonical/index outcome. A bounded per-conversation FIFO is enqueued
in reserved-sequence/commit-attempt order, including `not_written` and `uncertain` outcomes, and drained by one dispatcher
outside these locks. A failed terminal append must not suppress independently durable cleanup.
Keep at most 256 pending observations plus one in flight per conversation, one dispatcher, and
at most 4 KiB of scope/outcome metadata per observation; reference already bounded event data
without copying it. Capacity is reserved with
cancellable backpressure before entering the journal; observations retain event references rather
than duplicate text buffers. Reentrant history-only notice appends neither enqueue control work
nor wait for this dispatcher. Callbacks cannot await a future observation; turn settlement awaits
its terminal observation outside locks before releasing a held successor. Cancelled admission
retains the exact durable cleanup obligation and latches recovery, never acknowledges it as settled.
The generation-owned cancellation context releases reservations and terminal waiters on shutdown;
pending FIFO entries are not restart authority and cannot be mistaken for completed cleanup.
Task release may proceed from its independently
committed SQLite result/pending-release record; quota settlement uses its own episode/attempt row.
Room capture requires a committed canonical source sequence: a failed/uncertain source event fails
that capture and its current attempt rather than publishing unsupported output. Record failure
atomically in room state or retain its exact recovery obligation when that write fails. Failure
is monotonic: a later successful terminal observation cannot accept that attempt. Do not replay
room activity after a failed/ambiguous capture write; retry only the exact idempotent failure/hold
transition. Retain pending capture-failure references on the existing room attempt for recovery;
the FIFO itself is not restart authority. Existing task/quota/room rows own restart recovery.
Terminal callbacks
still settle/fail the exact room and cleanup obligations before a held successor is released.
A generic suppress-all-sinks-on-disk-error rule is prohibited. Non-transcript bounded health
notification and FS-03.R99 recovery are outside the failing journal path, so errors cannot recurse.
Use the current hubs, index repair and control services; do not add another workflow/event database.

**R40 — Freeze native selection once; realize it by operation purpose.** A versioned
execution contract (TS-02.R53) separates catalogue/display identity from the effective provider
model choice, effort/applied fast, permissions, native setup selector, personal authentication
origin and private native session-home reference. Existing composers select it; ordinary resume,
wake and rollback consume it without re-resolving catalogue/source defaults. Explicit model switch
or configuration refresh derives a new contract using existing precedence and consent.
Provider preparation receives an ephemeral purpose `fresh|resume|fork|quota_check`; purpose is
execution intent, not persisted user configuration. A cross-backend handoff chooses fresh with its
bounded bridge; compatible native load chooses resume. Fork uses its source contract and native
context, without new persona/primer. A quota check uses an allowlisted no-work projection or refuses
when equivalent routing/isolation cannot be proved. The real provider setup must satisfy TS-07.R19
before registrations or source teardown. Reuse adapters/resolvers/LaunchSpec; do not create a
parallel configuration manager or treat one set of prompt injections as valid for every purpose.

**R41 — Execution handles prove identity, control and finalization.** Registry launch
and resume use an explicit generation claim `launching -> committed|exited`; a runtime exit wins
against a later commit of that same claim. The current driver/child result must carry corroborated
PID, dedicated PGID, actual process birth identity, unique machine handle and wait/exit observation.
Late-generation teardown cannot delete a new claim. Installation/advertisement is not this proof.
Driver capabilities are requirements of a successful result, not optimistic booleans beside a
partially populated Tab. Viewer lifetime stays separate from process lifetime.

Extend existing owned-child/process helpers and TerminalDriver. For external drivers, use one
short-lived hidden command of the current Chuck executable (resolved without PATH lookup). The
new owned terminal view uses shell `exec` to replace its launch shell with this bootstrap, which
validates/reports the dedicated foreground process group/TTY before execing the provider with
exact argv, cwd and composed env. Preserve PID/birth and controlling-terminal semantics across
both execs; do not assume `setsid` can reacquire an existing terminal. Unprovable group/TTY ownership
refuses that operation. xterm may keep its direct equivalent.
No new long-lived supervisor or provider-auth service is introduced. The parent validates a
nonce-bound handshake within ten seconds and the driver's existing launch deadline before
acceptance, independently corroborating OS birth/group/foreground TTY and the exact driver view.
xterm wait or bounded OS-identity monitoring (at most one-second detection interval)
feeds the same generation-fenced exit path. Native session identity and process proof persist per
TS-02.R54; native ID never derives from display title or process ID.
*Implementation:* `Registry.Launch`/`Resume` share `claimStart`/`commitStart`; an exit reported
for a still-launching generation marks it exited without running exit teardown, and the commit
then fails with `ErrExitedDuringStart` after `Runtime.Stop` drops the dead handle, so the launcher's
rollback owns cleanup. Manual launch and Clone hold the new id's lifecycle claim (`launchClaimed`).
`runtime.ContainCommand` is the owned-command containment primitive (TS-12.R11). `Tab` carries
`PGID`/`Birth`; `startOwnedTab` refuses an unproved result with `ErrTerminalUnavailable`
(`terminal_unavailable`); external views are polled with `ClassifyProcess` at `exitPollInterval`
(1 s) and Cancel/Stop re-prove them first. The bootstrap lives in
`internal/runtime/terminal/bootstrap.go`; `cli.Execute` dispatches it before cobra.
- **R42 — A turn has one typed outcome, produced once.** `internal/runtime` resolves each
  turn's end into one typed value (completed, cancelled, failed, quota-blocked, provider-truncated,
  request-limit, refused, process-ended) in a single function. Normal prompt completion, a
  failed `session/prompt` call and a closed transport all call it; none builds its own stop reason or synthesizes a provider result
  to reach it. Status, quota settlement, inline-mail settlement and the emitted `turn_end` read
  that value and never re-read the raw prompt result. Outside the runtime, one exported decoder
  turns a `turn_end` event into the same value; Think Tank attempt settlement, the quota notice,
  fork points, the switch primer, reconciliation and transcript projection use it instead of
  comparing `stop_reason`. The server marks every root `turn_end` it sends a client — on the live
  stream and on whole and windowed transcript reads — with `outcome`, that decoded value's label
  (`completed`, `cancelled`, `failed`, `quota_blocked`, `provider_truncated`, `request_limit`,
  `refused`, `process_ended`; absent when unknown). Desktop and phone render that label and never
  classify `stop_reason`; `outcome` is a read projection and is never stored. The exit hook
  carries the resolved outcome of the turn an exit interrupts, so cleanup that runs before that
  turn's `turn_end` reports the same ending. The serialized `stop_reason` vocabulary and stored
  transcripts are unchanged. New process-exit events carry optional `process_ended` evidence to distinguish a
  process exit from a provider failure with the same reason. Without that evidence, a historical
  `error` still decodes as failed. Missing or unfamiliar reasons never establish completion.
  A prompt result the transport delivered before it closed is settled before the exit is
  handled, so it stays the turn's outcome; the exit then publishes its fatal process error, and a
  `turn_end` only for a turn it interrupts — never for an idle agent or an already ended turn.
  *Why:* three producers and about a dozen string comparisons let one turn read as successful to
  one consumer and failed to another (INV §20). *Verify:* table tests of the resolver over
  completion, cancellation racing completion, failure inside a successful result, quota refusal,
  RPC error and transport close; one test per consumer driven from the same emitted event; a
  source scan that fails on a `stop_reason` comparison outside the resolver and decoder (INV §17).
- **R43 — One resume start step and one teardown, including Switch.** Explicit resume,
  every wake, the Switch target start and the Switch rollback start share one step that composes
  the resume spec, starts the runtime, persists what the runtime reported, and on any failure
  after registration calls `teardownAgentRegistration`. Switch keeps its own ordering around that
  step (validate, stop the old runtime, remove the old registration, start the target, roll back),
  but removes the old registration and the failed target's registration through
  `teardownAgentRegistration` rather than a partial hand-written subset, and stops a target
  process that already started before rolling back. If stopping it fails, Switch reports
  `switch_failed` and does not attempt to start a replacement. Before the rollback start, Switch
  waits for a stopped chat runtime to relinquish its journal writer so the restoration can
  append through the inactive journal. It restores the previous runtime selection and the
  session-snapshot fields a target start replaces (selection, native session, bridge, launch
  object, contract, capabilities and context reading) in one store transaction, so identity and
  native session never disagree when the rollback start fails. It commits that selection as the
  transcript's newest session record so an index rebuild and archive search agree with it.
  A fresh launch whose applied write fails removes its session row, index rows, transcript and
  identity once its process is confirmed stopped. The launch and resume composers route their
  own partial-registration failures through the same function. API results, `history_handoff` and
  rollback outcomes are unchanged. *Why:* Switch and the composers are the remaining hand-written
  copies of a sequence INV §2 and §4 already require to be shared. *Verify:* the existing launch,
  resume and switch suites including `TestSwitchRuntimeKeepsTargetRegistration`; a failure
  injected at each branch after registration leaves no token, MCP session, hook-settings file or
  second process, for launch, resume, Switch target and Switch rollback alike.
- **R44 — Current-turn state has one owner and status has one writer.** After R42, the
  fields that describe the turn in progress (identity, active and cancelled markers, per-turn
  failure and quota evidence, pending permissions, tool tracking, the held and steer-fallback
  messages) live in one turn structure of `agentState` guarded by one lock, with the lock order
  against the remaining `agentState` locks written beside their declarations. Every agent status
  write, including Stop's final `done`, goes through one function that holds the status lock for
  the whole read-modify-write. Stop closes that launch's status writer so a late callback cannot
  overwrite the final row. *Why:* about eighty loosely guarded fields
  and a Stop that writes outside the status lock make each new turn feature a fresh race (INV §5,
  §23). *Verify:* both Go test variants and focused `-race` runs over cancel, permission, steer,
  held-message and Stop-during-turn interleavings; a test that a status write racing Stop cannot
  leave a state other than `done`.
- **R45 — A conversation turn has one beginning, one end and one durable row.** Every
  path that sends a conversation turn to the provider — a person's Send, the held successor, a
  promoted Steer fallback, the launched-task first prompt, the settled-chat continuation and each
  activation kind — calls one runtime function. It claims the turn gate, refuses a stopped or
  exited generation, and sets the turn identity in the critical section that claims the gate.
  The gate stays reserved through preparation and terminal callbacks so a newer prompt cannot
  overtake a held message. The caller's own preparation (inline mail, assignment input, the kind-owned pre-side-effect
  transition of R21) stays with the caller and runs inside that claim. No path keeps its own
  provider goroutine. The quota check's throwaway session and Codex session naming also send a
  provider prompt; they are not conversation turns and stay outside this function. Cancel checks
  the turn under its lock, writes to the peer after releasing the lock, and fences a successor
  from reaching the provider until the write finishes. Stop signals the peer before receipt
  or permission handling can block. One function
  ends a turn with the runtime's resolved outcome (R42), and the transport-closed path uses it
  for the turn it interrupts. It writes the row's outcome in the transaction that writes the
  turn-end status, so the two cannot disagree. A completion that has claimed its settlement owns
  that end even when Stop begins afterwards. If Stop finalizes first, it records the claimed
  outcome with its final status and publishes the same turn boundary before closing the journal.
  Stop can do this while the completion's quota callback is still running. The completion still
  owns the turn's quota refresh (FS-09.R83). A reservation with
  no begun turn or corresponding durable row produces no turn boundary on process exit.
  A failed end write is logged and shown as an error, and the turn still emits
  `turn_end` and hands its gate to the held successor. A turn Stop or exit overtakes after the
  begin but before the provider send marks its submitted requests `released`. The per-turn row every begin already writes (TS-02.R67) records
  the turn's generation, origin, state and outcome through the existing reset helper, in
  whichever transaction resets the turn budget today. A failed write refuses the turn on every
  path, as it does now. No request, claim, retry or recovery rule changes: R19–R21 and each
  domain's policy stand. Terminal-interface turns remain hook-observed (FS-07). *Why:* two start
  paths order reservation, binding and identity differently, so a queued turn can start on a
  process that has exited and leave a dead agent `busy`; an open turn exists only in memory, so
  every other component infers it from `status` (INV §2, §5, §15, §23). *Verify:* a source scan
  finds one call site for a conversation-turn prompt and names the exempt sites; a table test of
  the begin function over every entry path; a turn begun as its process exits ends
  `process_ended` and leaves no `busy` status; focused `-race` runs of begin against exit, Stop
  and Cancel; verify both orders of Stop and claimed completion against the stored outcome,
  final status, live and retained events and control observation; both Go variants.
- **R46 — Chat status is composed by one function from stated inputs.** One pure
  function in `internal/state` composes a chat agent's `status.state` from: how the last process
  ended (Stop or a reconciled exit gives `done`; an unexpected exit or a failed Switch gives
  `error` with its cause), whether a process is live, the live generation's turn row (a `running`
  turn gives `busy`), whether a permission request is pending (`waiting_input`), and that row's
  outcome (`idle` or `error`). A turn refused before it reached the provider, such as a stale
  mail wake, stores `not_started` and composes to `idle`; only a provider's own refusal stores
  `refused`. A row left by an earlier generation is read as no row. The runtime
  supplies the pending-permission input and calls the function under R44's status lock; Switch
  and exit reconciliation call it under the store's write. A writer that corrects only detail,
  trace, context or counts — the stale-status correction and the live republish — keeps the
  stored state and does not compose. No call site chooses a state itself. `busy` requires a live
  process and a `running` turn, so an exited agent cannot show it. Terminal-interface status
  remains the hook's report and passes through the same write. Every state a person sees today,
  in every situation, is the state they see after this change, except where the change names a
  defect that stops; the API and event shapes are unchanged. *Why:* seventeen call sites choose the state, and one of them can leave a dead agent
  `busy` (INV §1, §20). *Verify:* a table test of the function with one row per entry of the
  present writer inventory, asserting the state that site writes today; an assertion helper run
  after runtime and server tests that a chat agent's stored state equals the composition; the
  status-writer inventory test expects one composing site; a crash with a pending permission
  request records its resolution, as Stop does.
- **R47 — One function decides whether an origin may begin a turn on an agent.**
  Today each plane reads other planes' rows to learn whether it may use an agent: mail reads
  tasks and quota, tasks read quota and rooms, quota reads tasks and rooms, rooms read tasks and
  quota, the runtime reads quota, and the owner continuation reads all of them. One store
  function answers that question for a named origin from the task, quota, room, turn and process
  rows, inside the caller's transaction where the caller has one, and each read that decides
  admission calls it instead of reading another plane's rows. It transcribes today's outcome for
  every pair, including the pairs that differ by origin; it adds and removes no rule, and a
  difference between origins is a visible branch of that function. Reads that are not admission
  stay where they are: the in-memory lifecycle claim, the workspace rule for a stage target, the
  quota action lock keys, queued-input routing, quota's own compare-and-swap writes, and a read
  that feeds a plane's own write. Each plane keeps its own
  durable intent, periodic pass, attempt boundary and retry policy (R19). The lifecycle claim and
  the runtime turn gate remain the arbiters they are now. *Why:* thirty call sites answer "may
  this agent take a turn now?", and six questions are answered from different inputs (INV §2,
  §5). *Verify:* a table test with one row per replaced read, built from the archived inventory
  and re-read against the code, asserting today's outcome; an inventory test that the replaced
  sites no longer read another plane's table; the mail, task, quota, room and pipeline suites
  pass unchanged.
- **R48 — One way to make an agent run.** Extends R9, R16 and R43. Launch, resume and
  Switch compose their spec through one builder. Every origin that needs a live process calls
  one function that takes the lifecycle claim, runs the checks that origin makes today (passed
  in explicitly, none added or removed), registers, starts, and on failure tears down through
  `teardownAgentRegistration`. Stop paths share one stop-and-reap helper; after the leader is
  reaped it ends every remaining member of the agent's process group, shutdown stops agents
  concurrently within its budget, and `dashboard stop` waits longer than that budget plus one
  agent stop grace before it escalates. A write that follows a provider handshake updates only the
  runtime identity fields, so a rename made during the handshake survives; rename takes no
  new claim and answers as it does now. A project delete that removes a checkout repeats its
  running-agent check after it holds the project claim. No global lock is held across a provider
  start. Startup removes the identity and registration left by a launch that crashed before it
  persisted a session, preserving a process whose ownership cannot be proved. Startup restores
  the previous native selection when a cross-backend Switch left a stopped agent with its
  target identity and the previous session snapshot. *Why:* three
  hand-built specs that have drifted, five copies of stop-then-reap, a rename
  that a concurrent handshake overwrites, and process-group members that survive Stop (INV §2,
  §4, §5). *Verify:* the launch, resume, switch, wake, task, quota and room suites pass
  unchanged; one site builds a `LaunchSpec`; a rename during a handshake returns as today and is
  not lost; a TERM-ignoring member of the group does not survive Stop.
- **R49 — Derived control effects are recomputed, and a bounded pass cannot be
  pinned.** A control effect that follows a commit is a function of durable rows that a named
  periodic pass and startup recompute: parking the dependents of a parked task, projecting a room
  phase onto its run, and releasing a runtime after a reported or yielded turn. A post-commit
  call may wake that pass and carries no meaning of its own. A bounded pass over durable rows
  either changes each row it visits — a state change, a hold with a reason, a later due time —
  or advances a cursor. A due quota intent whose owner no longer exists takes the existing
  `owner_unavailable` hold; one whose owner could not be read this time is skipped as today and
  the cursor moves past it, and one already claimed returns to the due sweep with a later due
  time and reason `store_failure` rather than staying `claimed`. A row that cannot be decoded
  keeps its place in the page by its stored ordering keys. The pass reports it, reaches the rows
  after it and visits it again after the cursor wraps; a failed query is still an error. A
  settlement the store refuses, for a claim whose worker is gone, is retained by exact attempt
  and retried in bounded passes until it commits or another owner has decided the row. While 32
  such settlements wait in one owner, it admits no new claims. A lost
  compare-and-swap is re-read and decided again or returned to the caller, never reported as
  success. *Why:* the same two shapes
  were fixed in one place and found in the next (INV §9, §16, §18). *Verify:* one test
  enumerates each derived effect with its pass and each bounded pass with its progress rule; a
  parked prerequisite parks dependents created before, after and across a restart; eight due
  quota intents that cannot be claimed do not delay a ninth.
- **R50 — Each task state owns its columns, and commitment has one predicate.** Every
  write that moves a task to a terminal or parked state goes through one helper per target state
  that sets the columns the state owns, including the continuation and yield markers. "This agent
  is committed to a task" is one predicate shared by the active-assignee index, task admission,
  mail deferral, quota eligibility and room turn admission, and R47's function uses it. The
  queued-input routing predicate stays separate and named, because it differs on purpose. A quota
  hold is written only from a state a continuation can still follow and compares the revision. A
  row-shape assertion runs after every store test: a continuation marker only on a `ready` or
  `starting` task, a yield marker only on a `running` one. An exported store writer with no
  production caller is deleted unless it is already in the shrink-only `fixtureOnlyWriters`
  inventory for callers in other packages' tests. Remove an exception when its last test caller
  goes away or the writer gains a production caller. *Why:* one flag has three contracts depending on which statement
  wrote the state, and four copies of the commitment rule disagree (INV §2, §5, §10). *Verify:* a
  parked or finished continuation frees its agent for the next task; a cancelled quota wait is
  not re-armed by a later failed turn; the writer inventory enforces the fixture-only exceptions.

**R51 (implemented 2026-11-20; packaged live receipts owed) — Last-message editing is one same-agent lifecycle transition.** For
FS-01.R61, the server coordinates Edit through the existing lifecycle claim, runtime idle-turn
reservation and generation-scoped start/teardown seams. The reservation excludes Send, Steer,
held promotion and autonomous turn starts until edit preparation commits or aborts. The
reservation is taken under the runtime's turn-claim lock and refuses a claimed turn, held input,
a Steer fallback or open background tasks; every turn claim consults it under that lock, so
the two exclude each other. The durable idle row and turn_end are published before turn_end's
subscribers return and the turn claim is released, so an Edit in that brief window is refused as
busy with no effect; automated callers wait for the runtime's release, not the idle row. Validate
the active history revision, last user message and turn ownership under that reservation,
before acceptance. Refuse task/room ownership, unresolved input/permission, active background work,
quota continuation and unsupported history without changing any of them.

Prepare a provider session containing exactly the retained context through TS-04.R113.
Replace the old runtime under the same agent identity using the shared frozen-start composer,
with old-generation teardown complete before new registration. Keep the candidate unable to
send prompts, receive work or publish replay while preparing. Its provisional start records
the owned process generation in the edit transition and defers ordinary session-snapshot,
session_meta and visible status publication until the edit commit; reuse existing start hooks
with this explicit staging policy. TS-02.R69 owns the durable decision
across the journal and session snapshot. Before that decision, abort restores the original
selection/history and cleans up the candidate. After it, recovery completes the revised selection
before any Resume, input or activation is admitted. A post-commit provider-send uncertainty
belongs to the existing receipt's unknown state and requires explicit recovery.

The accepted receipt owns the replacement input throughout. It passes the same request id to
ordinary person-turn admission after the revised history/session commit. Do not let session
startup, history publication or HTTP retry submit it a second time. Stop serializes against the
decision: before it, abort preparation; after it, stop the revised response and release any
undispatched replacement receipt. Before the decision, Stop also stops the source agent;
turn Cancel aborts the edit and restores the source's previous running/stopped condition.
After the decision, turn Cancel uses the revised turn's normal cancellation semantics.
*As built 2026-11-20:* Stop and turn Cancel reach the edit through a per-agent control that
exists for as long as the edit's lifecycle claim, serializes with the decision, and is awaited
until the edit releases that claim. Group release reaches it as Stop does, once every other
member is claimed. An approved peer Stop aborts it only before the decision; afterwards it
waits and reports the revised run as one its approval does not cover. The staged
candidate keeps its launch generation in its running row, which carries no native session id
until publication. A preparing edit ignores SessionStart hooks, and a staged candidate does not
republish live usage onto the source's status row. Restart
reconciliation therefore cannot retain the candidate. The committed phase and the candidate
selection share one SQLite transaction; the live candidate then publishes its session_meta,
running session id and ready status before dispatch. Without a live candidate to publish (a
restart, or one that failed to publish and was stopped), recovery journals the selected
session's record from the snapshot. A post-decision failure stops the unpublished candidate and
completes the decision through the same recovery a restart runs, releasing the replacement.
Time-bounded preparation uses the existing startup deadline,
and late callbacks recheck both operation and launch generation (INV §1/§2/§4/§5/§15/§19/§23).
Verify FS-01.A43 through failure injection on both sides of the decision and send boundary.

**R52 — Task activation records stay small; task prompts carry current work.** For
FS-16.R60–R61 and TS-10.R63–R65, extend R21/R45's existing claimed-turn preparation with a
task-specific assignment read and pre-submission confirmation. This supersedes only the
payload-free model-prompt/fixed-fetch-instruction clauses for dependency/task continuations;
R18–R20's durable domain ownership and payload-free activation rows remain. The runtime receives
an intentional assignment with separately attributed metadata, not a new control-plane payload
store. No second scheduler, provider delivery-acknowledgement protocol, generic prompt-template
registry or new authority is introduced. Verify through FS-16.A42–A44, including an immediate
provider tool callback after confirmation and Stop before transport submission.

**R53** `(implemented 2026-12-01)` — Remove the OpenHands adapter and credential prober from their
registries, its executable and environment handling, and its catalog seed and starter.
Remove the type from server validation and browser schemas together. Use the existing
unknown-type paths. Shared ACP transport, launch and environment composition continue
serving the registered adapters. The cutover requires no persistent schema change. The single
catalog reader drops stored rows of the removed type before validation, so every consumer sees
the supported catalog and the next write omits them (FS-09.R86/A55).

**R54 (planned) — One runtime generation drains the chat follow-up queue.** For FS-03.R132–R135
the existing per-agent turn gate coordinates chat Send, head claim, queued edit, withdrawal,
promoted Steer and teardown. The receipt store is the queue authority (TS-02.R73). The live
generation may append up to five entries when a turn is active or older follow-ups are waiting.
Completion and Cancel hand the gate directly to the oldest pending entry within the same critical
section. Automatic prompt callers retain their existing admission boundary. Ordinary Send cannot
overtake the head. The assignment continuation and explicit Steer keep their separate admission
rules. Empty Steer claims the displayed head and revision. Its claim reserves capacity until
settlement, so a definite provider refusal can restore the entry at the head. A confirmed
no-consumption Steer fallback transfers the same claim to the next ordinary turn.
If the idle Steer's pending receipt cannot be recorded before the native call, release its
reservation or run the exact queued successor claimed during fallback. Verify with a faulted
receipt write and a concurrent Send, including an ordinary turn after runtime restart.

Queue claims fence the exact generation, turn and receipt revision before any provider write.
Every receipt-bearing prompt turn on this path, queued or direct, crosses these durable points in
order. The receipt is the single authority for delivery, visibility and search (TS-02.R73).
1. The claim commits `claimed` with `index_pending` set and reserves the turn. This is the
   admission point. The HTTP acknowledgement (TS-03.R99) may answer from here on and claims
   only admission.
2. The canonical user event is appended with `delivery: "pending_write"`. Readers hide it.
3. The runtime appends a `prompt_written` marker for the request ID and syncs it. The marker
   must return `CommitCommitted`, meaning it was appended and synced. A line that was appended
   but not yet synced, or that ends `CommitUncertain` or `CommitNotWritten`, proves nothing.
   The receipt is still `claimed`, so readers hide the event even if they read the line before
   the sync failed. On any non-committed result, the runtime releases the receipt as `unsent`,
   surfaces the history error and sends nothing. The append defers index publication and live
   publication to the receipt boundary.
4. The transport write runs through `writeMessage` with a pre-write hook. Use the receipt-bearing
   call's context for the slot wait and final cancellation check. After marshaling the frame,
   acquiring the write slot and passing that final context check, the hook commits
   `writing` against the exact claim. The hook also checks transport closure while it owns the
   slot. The first byte is passed to the writer only after that commit succeeds. The
   `writing` commit is the reader-visible proof that the marker was committed, and the point
   after which a frame might reach the provider.
   - Transport refusal before the hook commits is a definite non-write. That covers a transport
     closed before `Call` registers the request, a marshal error, a slot wait or context error
     before the hook, and a hook commit confirmed to have left the receipt `claimed`. The runtime
     releases it as `unsent` with the same hiding as step 3. Recovery offers an ordinary
     resend without a duplicate warning.
   - Any error after the hook commits may have left a partial frame. That covers a writer error,
     a closed pipe during the write, and cancellation that retires stdin mid-write. The receipt
     settles `unknown`, and recovery carries the FS-03.R100 duplicate warning.
   - If the hook cannot confirm the outcome of its receipt commit, it sends no bytes and
     rereads the exact receipt before settlement. A surviving `writing` receipt follows the
     possible-write repair. A surviving `claimed` receipt follows the unsent repair. The turn
     remains fenced if the database is unavailable, until repair can establish which state won.
     A writing receipt whose `unknown` settlement fails also keeps the turn fenced. If Stop or
     exit takes the fenced turn, the runtime retries claim settlement for up to ten minutes
     after teardown. Startup repair owns any claim that still needs settlement.
5. The runtime settles the receipt from the shared turn classifier used for quota and session
   failures (TS-04.R86/R105).

Readers resolve every pending-write user event against its receipt. The event is visible in
history, the transcript API, the live projection and search only when the receipt is `writing`,
`submitted` or `unknown` for that exact request. A receipt that cannot be read hides the event;
only a confirmed missing receipt falls back to the marker. Every process that rebuilds history or
search, including offline `chuck reindex`, reads the receipt store. The stream signals visibility
after the receipt commit. A tail reader that already advanced past the hidden event must
reconcile it by request ID on invalidation or reconnect. A `claimed` or `released` (`unsent`) receipt hides the event
and its marker regardless of what reached disk. Legacy user events without a delivery field
remain visible. Only after the receipt reaches `writing` may the indexer add the prompt text
to any searchable document, including shared documents used for matching and snippets. An index
failure leaves `index_pending` set. Clear it only after successful index publication or repair.

Consumption evidence is correlated provider output attributed to the turn. As in FS-03.R100, that
output is assistant message or thought content, a tool call, a plan, or a permission request or
question. Failure records, rate-limit or usage updates, notices and the prompt result itself are
not consumption. A turn the classifier completes as success settles `submitted`. Correlated
output during the turn also settles `submitted`, whatever the terminal outcome. A turn classified
as quota, terminal failure, unknown or provider error settles `unknown` when it has no correlated
output. That includes an `end_turn` result carrying typed failure metadata. Retain the receipt
under FS-03.R100. Bind quota ownership before exposing uncertainty so FS-01.R42 automatic
continuation suppresses the offer until failure or unavailability. A successful continuation
settles it through the existing source-request path. A failure, Stop or generation
fence before `writing` releases the receipt as unsent and appends a `prompt_unsent` settlement
when the journal accepts it. A receipt that reached `writing` without consumption evidence settles
`unknown` under FS-03.R100. Its user event stays visible with the duplicate warning. Once the gate
can accept a turn again, it considers the next entry through the same path. A history or storage
refusal that also prevents the next entry from starting leaves the rest available to withdraw or
recover and surfaces the blocking error. The runtime retries admission only when the existing
blocker clears. Reuse the prompt preparation and transcript path, correlating history by the
original Send request ID.

The quota gate controls when the current generation can drain again. A quota continuation has
priority and its completion re-enters the same gate. Clearing the quota gate on a still-live agent
reconsiders the head when ordinary turns are admissible. A blocked generation with an empty queue
keeps the existing manual Send path. With pending entries, two operator actions request manual
admission of the head. One is an accepted Send, which appends within capacity. The other is
**Send now** for the displayed head and revision, which needs no capacity or steering capability
(TS-03.R99). Native Steer keeps its busy and capability gates (FS-03.R50). Empty Steer during a
busy turn keeps its approved promotion meaning.

A manual request is evaluated under the turn gate in this precedence:
1. **Gate free.** `RequestQuotaManualAdmission` runs as one state transaction. It cancels the
   current episode under FS-01.R43 unless an attempt is active, binds the head turn manually and
   claims the head. The gate clears the in-memory block for that generation, and the head starts.
   An active attempt is an episode in `claimed` whose current token has `provider_started`. A
   settled episode that still carries `provider_started` is not active.
2. **Gate reserved by this generation's quota continuation**, from the runtime turn reservation
   through the attempt's settlement, whether or not `provider_started` has committed. The
   request records a pending manual admission on the head receipt (TS-02.R73) and returns
   `held`. If the attempt has not committed `provider_started`, the same transaction cancels the
   episode, so `AdmitQuotaTurn` fails its compare-and-set and the reservation is abandoned
   without a frame. A started attempt runs to its own settlement.
3. **Gate held by any other turn.** Send is appended, and that turn's end drains the head. Send
   now returns `409 turn_active`.

Every release of the turn gate on a live generation checks the head for a pending manual
admission before re-blocking or idling. That covers turn end, an abandoned reservation, a hold
or deferral without a turn, and a provider-start refusal. If one is pending, the gate runs
step 1 against the current episode. That episode may be a replacement written by
`observeQuotaTx` when the continuation hit quota again. Step 1 cancels it as an inactive episode
and starts the head once. After a successful continuation, the turn end claims the head through
the ordinary drain. Any head claim clears the pending admission. Replacement or teardown releases
the entries and their pending admission. A new quota failure on the head re-blocks the
generation and leaves the remaining entries in order. Withdraw, edit and recovery Send never admit
the head. Stop, archive, transport exit and generation replacement close admission before
releasing the old generation's remaining entries.

Startup repairs before serving sessions, with the receipt as the authority. It releases `claimed`
receipts as unsent. It settles `writing` receipts `unknown`. Their markers already committed.
For every receipt with `index_pending`, it reconciles the transcript and search index. Receipts
that are `unknown` or `submitted` with a committed marker are
re-indexed idempotently. Released `unsent` receipts get an idempotent `prompt_unsent` settlement
if any marker line exists, and any index entry is removed. The flag is then cleared. Pending manual
admissions vanish with the released entries. Late callbacks can settle only the exact claim they
owned. Whole-turn Edit continues to require a clear turn gate, including the absence of queued
follow-ups (R51).

### Dashboard ownership across WSL restarts

**R55 — Verify the dashboard process for the selected Linux home.**
For FS-10.R37/A21 and FS-22.R4, keep one dashboard per Chuck home across WSL shutdown,
PID reuse and concurrent starts. Extend the existing private `dashboard.pid` record
additively with the Linux process birth at TS-02.R54 precision: the kernel's boot ID and
the process start in clock ticks since that boot. A wall-clock birth would move when WSL
corrects its clock after the host sleeps, and a live dashboard would then look exited.
Keep PID and port readable.
Use the CLI's shared pidfile boundary for foreground and detached start, Stop, open,
operator port discovery and the offline reindex gate. Reuse the kernel birth reader
and owned, exited and unverified distinction. Treat permission denial as unknown
unless independent evidence proves exit. No PID-only claim, default port fallback,
new agent generation format or Windows PID mapping.

Serialize Linux dashboard admission and offline reindex per physical home with an
exclusive advisory lock held through the protected work. The actual server holds
the dashboard claim from before opening the database through cleanup. For detach
let the child acquire and publish its own identity and acknowledge startup to its
parent. Publish only after binding the chosen loopback port and completing required
startup recovery. A competing or failed start cannot replace a live record.
Keep the claim out of agent children. Atomically
publish a synced owner-only record and remove only that same generation under the
claim. An abrupt exit releases the claim even if its record survives.

Corroborate the recorded process and port against the selected home's physical
lock file before routing or initiating Stop. The Linux dashboard locks byte zero
through cleanup and holds a separate open file description lock at the port
offset while published. Record its descriptor and verify the kernel lock via
procfs. A copied record or missing proof authorizes neither action.

Admit HTTP requests and background dispatch only after publication succeeds.
On startup failure use the same bounded agent teardown as shutdown for any
runtime created during recovery. Revoke routing before the listener closes on every exit, including Serve failure.
If record cleanup fails, report the error and retry under the home claim.
Check readiness on the recorded port under TS-06.R43.
Health and version alone cannot identify a home. Across TS-03.R64 and legacy launch,
resume and pipeline requests, pin one target per invocation and use one Linux loopback dial path. After connecting
and before sending request bytes, recheck the original record and live owner,
including on retries. Never follow redirects. Refuse a different owner
on redial. A cached port cannot authorize a request to a replacement listener.

For Linux Stop open a pidfd before comparing live birth with the record and use that descriptor
for both graceful and escalated signals. If unavailable, refuse to signal. A replaced
record or process cancels the action. Confirm exit before reporting success. A proven
stale record can be retired under the claim without signaling. Refuse ambiguous live
legacy records, unreadable proof or damaged records with bounded guidance to check
the original dashboard, close it from its owning environment and retry. For corrupt
or ambiguous legacy records document how to set aside the record after independently
verifying that no dashboard is using that home and preventing concurrent starts. Do not
invent birth evidence or permit offline writes on uncertainty. Preserve macOS behavior.

After restart use normal running-row and terminal-driver reconciliation (FS-01.R20–R21,
TS-02.R54), task and pipeline recovery. Browser reconnection observes those results
through existing snapshots and streams. It grants no launch, delivery or replay authority.

*Implementation:* `internal/cli/dashboard_owner*.go` owns the record, claim and client
dial. The claim is an open-file-description lock on `{home}/dashboard.lock`, a file that is
never removed. `server.OnReady` publishes and `server.OnClosing` withdraws.

### Session opening and agent lifecycle

**R56 (implemented 2026-12-26) — One owner coordinates the agent lifecycle.** Extend R3–R4, R9, R16 and R48.
Server retains construction, transport, access checks, readiness, shutdown, scheduling and ordered
event dispatch. Behind its adapters, one lifecycle owner runs claimed launch, resume, guarded
stop, replacement and recovery. Move each operation with its private state inside server first.
Extract to `internal/agentlife` only where it can depend on runtime, the existing stores and
narrow capabilities without importing server, HTTP or feature services. Otherwise keep that
operation local behind the same ownership boundary. This supersedes only the package and
helper locations in R3, R6 and R16 as their callers move. Replace each displaced path.
Keep one SQLite writer, existing transactions, error projections and remote exposure.

Runtime owns child control, provider communication, turn reservation and settlement. Lifecycle
uses interpreted provider facts and reports execution identity and effects. Work owners retain
R19–R21 and R47 eligibility, spending, receipts, cancellation, recovery and retry decisions.
No origin switch, general workflow engine or replica of Server's dependencies in lifecycle.

Server composes a private lifecycle owner that holds the per-agent gate, registrations and the
claimed start, resume, stop, replacement, staged Edit candidate and startup recovery operations.
The owner has no reference to Server. Callers keep the claim, their eligibility checks, spec
composition, receipts, quota cancellation and HTTP replies. Only the owner starts or stops an
execution through the registry, apart from Server's shutdown. The first R56 checkpoint kept
that owner in server while Edit, Fork, peer Stop and Follow-up publication used the gate directly.
R86 moves it to the agentlife package after encapsulating those operations.

**R57 (planned) — Share chat opening by native operation.** Inside `internal/runtime`,
`ChatRuntime.Start` and `Resume` select an explicit open operation and publication path.
One opener owns contained spawn, process proof, transport drain and exit observation, initialize,
negotiated setup, session RPC and configuration through transfer or discard. Preserve existing
deadlines, cancellation, bounded startup diagnostics, credentials, initial settings and effective
read-back (R40–R41, TS-04.R121). New accepts a new session only on an intentional fresh path.
Load carries the current registration and cwd, suppresses replay through the response while
retaining replay evidence, keeps the requested ID on an absent echo and enforces existing
provider-specific identity checks. A rejected load never falls through to New. Fork preserves
source, cursor, qualification and cleanup proof (R35, TS-04.R128). Preserve the native operation
independently of whether the registry caller launched or resumed. Isolated quota checks, sidecars
and history cleanup may share child mechanics only with their own authority, persistence and
disposal limits intact. They acquire no ordinary chat publication or messaging rights.

Ordinary chat opening shares process preparation, initialization and configuration inside
runtime. Start and Resume select the native New, Load or Fork path before their operation-specific
publication. Each retains its existing compensation for the session and journal it owns.

**R58 (planned) — Preserve each publication point.** Keep R41's launching sentinel and exit
fence. The opener transfers responsibility for a configured candidate once. Every earlier
failure unwinds owned resources, including journal and private native artifacts under existing
proof rules. Control of a child for cleanup alone cannot admit user or background work.

- Ordinary start and resume keep their distinct transcript setup and session metadata order,
  running and status writes, runtime installation, registry commit and applied identity write.
  Preserve Clone's copied prefix and marker. An exit winning before registry commit fails the
  ordinary start and leaves compensation with its caller.
- Staged Edit installs a controllable runtime with a running row lacking a session ID. Defer
  the candidate's metadata, selection, usage and ready status until the R51 decision and
  `PublishStaged`. Preserve first-edit allocation and disposal proof.
- Connected Antigravity startup retains the selection, transport, process and generation checks
  through `PublishConfirmedChatStart` and registry installation under confirmed admission.
  Preserve the separate qualified fork commit of private history and identity. Recheck durable
  publication on ambiguous failure. A committed child survives a subsequent exit as a
  discoverable agent. Unknown publication remains pending and never authorizes child deletion.

**R59 (planned) — Separate archive reservations from execution claims.** The archive gate
owns counted starts, transitions and cancellation. Reserve before waiting, block later starts,
and recheck cancellation under the gate mutex before granting the reservation, including after
the last older start drains. Release and notify on cancellation. Preserve R16's agent/group
archive order and project drain.
Server composes a private archive gate that owns its mutex, reservation counters and notifications.
The lifecycle owner controls exclusive per-agent claims, Edit controls, checkout holds and
shutdown admission. Server composes that gate separately from archive reservations and
keeps checkout holds under the same mutex as their claims. Pass a held scope to claimed
operations. They cannot reacquire or release the caller's claim. A claim has one final
release, including on error. Keep nonblocking
contention outcomes, group reservation before stopping members and the approved peer Stop's
atomic inheritance of an interruptible matching Edit claim through worker completion
(TS-04.R95). Refuse stale targets and preserve decision and read-back exclusions.

Honor reserved launch identities and generations under the same claim. Expose exact-turn
cancellation through `Registry.CancelGuarded`. Preserve `Registry.StopGuardedIdle` for room
cleanup and deferred release (TS-10.R48). Atomically require the matching generation and
either idle or, for a release observing turn end, that exact settling turn. A newer private
turn on the same generation survives. Keep immediate release distinct. Without a live owner,
check the recorded generation before the existing orphan proof and reap.

Serialize follow-up origin validation through result commit against replacement, including the
idle native head and store attempt checks. Moving the lock must preserve which caller waits and
which gets a stale result. Keep the existing guarded publication together until equivalent
exclusion is proved. No new database, filesystem or provider waits under shared gate mutexes.

**R60 (planned) — Preserve checkout exclusion across owners.** Extend R26 and TS-12.R15–R16.
The held start records the canonical checkout path before readiness for every binding, including
an ordinary cwd alias. Keep it through claim handoff and final release, overlapping the durable
running record on success. The same gate either admits the start or reserves removal. Refuse
conflict immediately in both orders. Waiting here while holding workspace ownership can deadlock
readiness. A removal reservation also excludes another removal through the same canonical path.
Resolve paths outside the gate mutex, including inspection of a removal or a held checkout.
Under the removal reservation the workspace
owner rechecks durable users across bindings and process proof even after restart. Uncertain use
blocks deletion. Keep consent, Git checks, preparation, removal persistence and reconciliation
with the workspace owner. Release the reservation on every return.

**R61 (implemented 2026-12-25) — Separate composition and registration.** One composer resolves catalog,
persona, knowledge, environment, permissions, federation and provider selection into the existing
single LaunchSpec builder under a held start. Keep fresh checkout resolution before selection
where it determines cwd, R40 frozen continuation and explicit refresh, and R48 runtime-only
identity updates. The lifecycle owner binds registration to the claimed agent and generation.
It owns tokens, settings and messaging files and sessions, including partial construction.
Complete ordinary registration before opening. For Antigravity chat preserve source preflight
before remembering the token, then complete messaging exactly once after initialize using both
qualification and the peer's report offer, before the session RPC. Keep terminal-specific
delivery and refusals. An obsolete callback cannot register or revoke a successor.
The registration regression replaces a pending Antigravity generation before its first callback.
It checks that the delayed callback is refused and the successor retains its messaging session
and MCP configuration.

Use one generation-checked teardown for partial setup, refusal, stop, exit and replacement.
Retire the old registration before installing its successor. Requested stops already own the
claim. Unexpected exits wait for it and recheck ownership before teardown. Keep generation-bound
exit notifications and existing failure handling when process cleanup is unproved.

**R62 (implemented 2026-12-25) — Keep authorization, activation and delivery distinct.** Under the claim,
stopped resume checks archive, recovery, running row, snapshot and selection gates before
offering the validated selection to the caller for authorization. Preserve existing earlier
domain reservations. A mail opportunity can become non-replayable here even if checkout then
fails. Prepare the checkout, register, open, publish and finish required rewind read-back before
post-resume activation. Ordinary prompt wake retains its separate submission. Running activation
skips opening. Both running and resumed activations hold the lifecycle claim through turn start
and preserve R21 admission with the actual agent, generation and turn under the runtime turn
reservation. Runtime retains prompt preparation and assignment confirmation before sending.
Return domain commitment and runtime handoff independently. Neither establishes a provider
write or delivery receipt. An attempted task start that fails follows the existing task attempt
rule even when the runtime refuses. A lost claim before the attempt spends nothing.

Use a common wake operation only after stopped mail, task refusal, changed room, quota
supersession and Switch rollback prove these boundaries. Keep a caller's outer sequence over
shared claimed operations wherever unification would move a check, lock, effect or retry.

**R63 (implemented 2026-12-25) — Three outcomes after resume.** While still claimed, distinguish keeping the
runtime (including an idle resume after room change), ordinary claimed Stop (including existing
post-resume activation errors), and discarding only the invalidated new execution. Ordinary Stop
keeps the matching quota snapshot and cancellation rules, including history still closing.
Discard never invokes manual control. For a stopped Antigravity quota wake with selection proof,
disablement or a failed claim recheck after resume releases policy locks before bounded
failed-start cleanup independent of request cancellation. Verify execution ownership, send no
prompt, emit no continuation notice and preserve any replacement schedule. A failed stop keeps
the existing recovery evidence. Preserve separate policy-read failure and other providers'
existing outcomes.

Quota retains its action claims, policy and configuration locks through the existing admission
points. Running admission tries the lifecycle claim without waiting. Stopped admission releases
policy before resume and revalidates under the claim, including episode, revision, attempt,
state and selection at their existing boundaries. Release every acquired guard on all paths,
including early policy unlock before discard.

**R64 (implemented 2026-12-25) — Preserve replacement and recovery decisions.** Keep replacement separate
from wake. Switch validates before disturbing the source, fences and stops it before successor
setup, and preserves R43's journal release, restoration transaction and rollback. Client
cancellation during preflight leaves the source running. Once teardown begins, complete cutover
or recovery independently of client cancellation. Server shutdown cancels provider preparation
and new runtime starts while retaining the source's recoverable identity and conversation.
Unproved target
shutdown blocks another start. Keep terminal cutover evidence. Failure to append the switch
marker after cutover leaves the target active and returns TS-03.R73's refresh error.

First-message Edit keeps R51's durable decision and restoration. In-place rewind changes the
same native session, resuming only if needed. Record intent before sending. Once sent, Cancel
cannot withdraw the rewind. Stop leaves an unresolved result for read-back. A lost answer
requires read-back before conflicting operations, never speculative rollback or resend
(TS-04.R127).

Keep `recoverAndPublish` order. Recover incomplete starts, terminal transitions, unpublished
forks and interrupted switches, then resolve open edits before ordinary reconciliation. Retain
existing per-record warnings, proof refusals and fatal recovery gates. Work owners recover
their own rows in existing order before readiness. Shutdown closes admission and drains claims
within the existing budget before registry shutdown and registration cleanup. Preserve R41
orphan verification, bounded parallel stop and late-generation fencing across restart.

### Chat turn reservation and handoff

**R65 (implemented 2026-12-25) — Install a reservation once under the turn lock.** Within R44–R45 and
R54, share the operation that advances the sequence, occupies the gate and installs the
executing identity with its existing per-turn resets. Use it for direct claims, newly
claimed queue entries and a Steer fallback that needs a successor. Compute the prospective
queue ID by the same rule without advancing. Install it only after the exact durable claim
and usable input are available. Keep an existing Steer reservation's generation, turn ID
and cancellation when `promptRequired` hands the exact same input and claim to an ordinary
prompt. When the reservation ends and a different queue request takes the gate, claim its
exact receipt with a fresh turn ID and install that identity under the same turn lock.
The old reservation's Cancel marker and grace timer apply only to its generation and turn.
Recheck that identity before escalation and preserve the existing Cancel write fence before
the successor can submit to the provider session.
Share the inverse for abandoned reservations that currently clear both the gate and
identity. Retain caller-specific eligibility, reset timing, compensation and retry rules.
Keep resolved permission and question IDs when handing the gate to a Steer whose
native reply is outstanding. Clear them on a direct reservation, a usable fresh queue
claim, or handoff to a fallback whose `promptRequired` reply is already recorded.
Never turn refusal into ordinary completion or release the gate between eligible owners.

**R66 (implemented 2026-12-25) — Scope the prompt decision to the executing turn.** Use the existing
prompt decision installed at R45's final begin check as the evidence that the current
reservation began. Retire the separate `begunTurnID`. Detach the decision under the same
lock when completion clears the executing identity, before any successor reservation.
Keep captured waiters valid. A closed decision still belongs to its prompt through
settlement. Reuse one begun check for live busy updates, correlated consumption and
strict task reports, retaining each consumer's additional guards. Beginning alone proves
neither a write nor consumption. R54's exact receipt remains authoritative.

Preserve R42–R45 in full. Keep the last settled identity across refused reservations for
owner continuation. Keep EOF's decision and settlement waits distinct, completion's claim
against a later Stop, Stop's final status fence and the synchronous callback boundary before
handoff. No new Stop wait or change to exit arbitration. *Why:* reusing an old decision
can give a pending Steer the previous prompt's authority. The newest sequence can also
name a refused turn. *Verify R65–R66:* race a held successor against Send, refuse the
next begin before owner continuation, and check busy, output and report eligibility on
both sides of a delayed Steer reply. Retry a resolved permission while the native reply
is outstanding and after consumption without a successor. Verify a ready fallback and a
fresh queue claim clear the prior ID. Cancel a waiting Steer reservation, queue a new Send,
then acknowledge Steer consumption. Verify the Send's fresh receipt claim, one provider
prompt for that Send and no stale interrupt after handoff. With `promptRequired` for a
cancelled receipt-bearing Steer, verify the original claim is settled unsent with zero
prompt writes. Exercise result before EOF, Stop, quota and failed receipt and end writes
against the existing event, row and delivery contracts.

### Server composition and application services

**R75 (planned) — Keep one composition root and independently callable operations.**
Specialize R3 and R56. `server.New` wires concrete owners. Server retains listener and worker
lifetimes, HTTP decoding and bounds, authentication, wire and SSE projection and explicit
coordination (R76–R77). Keep MCP identity and tool projection at the messaging boundary.
Adapters pass authenticated caller scope, cancellation and validated input to a named operation.
Return the committed identity, disposition and typed failure needed by that caller. Preserve
existing validation order, refusal codes, retry classes, empty values and omissions. A failed
response or detail read after commit cannot authorize repeating the effect.

Move each operation with its private state inside server first. Give it the store and only the
capabilities it uses. Prefer concrete collaborators and small consumer-owned contracts where
execution needs substitution or imports would cycle. Test policy with a temporary state store
and controlled execution without constructing Server, starting HTTP or spawning a provider.
Move a cohesive owner into an internal package when that separation holds. Application packages
must not depend on server or its transport adapters. Keep any remaining coordination explicit
in server if moving it would require a Server equivalent, access to lifecycle locks or a new
scheduler. Remove the superseded path with each migration.

Keep execution dependencies specific to the operation. Pass validated selection to the
domain's authorization step and the actual generation and turn to admission under R62.
Return the domain decision separately from handoff and receipt evidence. An owner needing
to cancel a turn supplies its exact identity. Stopping a process requires its own ownership
proof. Expose neither raw lifecycle locks nor an unrestricted registry to a moved service.

Local access checks wrap the whole mux (R2, TS-05.R23). Keep remote route classification
independent of handler registration and service availability. Every loopback method and pattern
requires an explicit allowed or denied decision. Unknown routes stay denied. Preserve the
separate tailnet guard, pairing, revocation, body and field filters, file authority and event
projection (TS-13.R4–R6, R21 and later amendments). Never derive exposure from shared operations.

**R76 (planned) — Keep recovery, scheduling and shutdown ordered.** Extend R20, R49
and R64. Keep construction-time attachment recovery failures scoped as today. Preserve a
conversation's copies on a failed read and the receipt admission gate on a global failure. After
launch and Edit recovery, start reconciliation, recover quota claims and repair notices, recover
mail, reconcile removing workspaces, recover tasks, then rooms, synchronize recovered room
phases and run pipeline startup. Keep the existing warning versus fatal decisions.
Gate normal dispatch and HTTP serving on successful readiness publication. Failure closes
the listener and drains owned execution. Preserve worker startup order and lifetimes.

Keep one task tick. Invoke quota notice repair and continuation dispatch, task cleanup, pipeline
reconciliation and missed stalls, task waits and parked sources, due time arms, schedules,
starting-task recovery, queued input and ready dispatch in that order. The separate room loop
dispatches room work, then synchronizes pipeline phases and accepts outputs without joining
those workers. Keep independent activation and follow-up workers. Move each pass with its
progress rule, cursor, caps, missed-work signal and recovery path. Preserve bounded asynchronous
starts across passes and immediate dispatch of committed work under server lifetime. Serialize
shutdown with task admission between batches. End server lifetime, quiesce lifecycle claims,
shut down agents, then disable remote service, cancel streaming requests, withdraw the listener
and finish HTTP shutdown within the existing budgets. No new parallel fan-out or timers.

**R77 (planned) — Order feature effects against the reporting execution.** Keep R39's
committed history publisher separate from control observations. Preserve unretained permission
reachability and question refusal. On the observation path confirm applicable quota progress,
capture matching room activity, then handle permission and question events under their current
commit gates. Quota-blocked endings skip ordinary task notification and room completion.
Otherwise launch asynchronous task turn-end handling with the observed agent, generation and
turn, then finish room settlement synchronously before successor release. Preserve exit as a
separate path after generation-safe registration handling. Deliver cause to tasks, cause and
ending to rooms, then clear matching permission tracking and pipeline attention. Do not infer
a turn from current registry state or require a new terminal feed. Runtime retains reservation,
preparation, assignment confirmation, settlement arbitration and successor timing. Keep this
boundary independent of the reservation and prompt decision changes in R65–R66.

**R78 (planned) — Keep shared decisions transactional.** Extend R5, R19–R21 and R47–R50.
`internal/state` remains the one SQLite writer. Keep one admission predicate in the caller's
transaction, the separate queued-input predicate, and one implementation of each durable
transition. Keep source and activation, task claim and capacity checks, schedule occurrence and
advancement, and receipt and queue ownership changes together at their existing transaction
boundaries. Preserve pre-effect reservations and compensation. No process or provider call
inside a write transaction. Keep post-commit kicks recoverable by their named passes.

Move direct attachment recovery, tracked file and command, remote tracked-file authorization
and search-match SQL to named state or history reads as their consumers move. Preserve existing
database selection, context, byte limits before content reads, ordering, error distinctions and
fail-closed access. Keep path verification at the access boundary. No per-table repositories,
new storage or broad database handle in a feature contract.

**R79 (planned) — Separate room decisions from execution and run progression.** Extend
TS-14.R1–R14, R19–R23 and R26. Move matching, bounded capture, redaction, failure fencing and
synchronous finish together. Match attempt, activation or token, generation and actual turn.
The first move kept one private room-turn service in server, with the state store, tool-name
catalog and publication callbacks. R87 moves that service and room dispatch into the rooms package.
Server retains the runtime observation and exit hooks, loop order and post-commit pipeline
acceptance kick. The room-turn service owns capture and retained failure state and returns the
result of synchronous settlement.
Preserve the atomic contribution, allowance, checkpoint, boundary input, room transition and
activation retirement. Keep hidden parallel openings and ordered release. Ordinary and quota
attempts share the room admission and exact pre-delivery failure compensation. Preserve
the failure fence for an uncommitted source event even when its type would normally be
filtered. Retry recording a failure without replaying an uncertain attempt.

Move progression, opening slots, setup and judge work only after R59–R63 can supply reserved
launch, guarded activation, exact-turn cancellation and guarded owned-generation stop including
restart proof. The participant setup checkpoint keeps placement, slot claims and launch outcome
recording in private room progression. It calls the ordinary reserved launch with the committed
identity and generation, and publishes each recorded result before requesting another pass.
Private room progression also owns bounded opening starts, opportunity selection, eligibility
and attempt admission. Server supplies lifecycle claims, ordinary resume and guarded activation.
Admission uses the execution's generation and actual turn ID and opens capture before prompt
start. It compensates a committed attempt on start refusal. A changed room can leave the
resumed agent idle. Private room progression reserves and publishes the fresh judge before
ordinary launch, then records and publishes its outcome. It also closes pipeline rooms durably
before targeting matching turns and marked owned launches. Server supplies exact-turn cancellation
and guarded owned-generation stop. Pipeline reconciliation waits for marked teardown even when
the launch outcome lands after the cleanup pass reads the room. Keep progression local while
server owns the execution and teardown authority.

**R80 (planned) — Keep quota policy with its episode.** Extend TS-10.R39–R47 and R62.
Consume normalized provider evidence, applicable snapshots and check outcomes. Keep provider
interpretation with its producer (TS-04.R140–R141/R143). Quota owns schedule timing,
due ordering, owner eligibility, action keys, manual snapshots, checks, claim and deferral,
settlement, notice repair and restart.
Retain each work owner's admission mutation, including R79 room admission, and the quota hold
before generic failure processing. Require matching episode, revision, state, attempt and
selection at their existing gates. Keep R63's nonblocking claims, policy lock order, separate
invalidation cleanup and guaranteed release even if quota keeps its own outer sequence.
After committed admission, a refused start without a turn ending must take the existing
hold path. Only corroborated continuation progress or successful completion authorizes its
notice. A check, available quota or successful synchronous return cannot establish delivery.

The first checkpoint keeps due ordering, the cursor, the shared worker cap and the
durable claim in a private quota operation. Advance past each visited intent,
including contended and unavailable owners. Resolve the owner and its action keys
before taking the nonblocking action claim, then read policy and commit the exact
claim under the existing policy and configuration locks. Server invokes the pass
after starting quota cleanup and supplies post-claim execution. Only a scheduled
intent offers a fresh snapshot precheck. Check and continuation keep their own
execution gates, including the room owner's admission.

The check settlement checkpoint keeps exact probe-session receipts, check outcomes,
episode-bound selection evidence and bounded cleanup retries in a private quota
operation. Server supplies check admission, provider selection and isolated execution.
Settlement clears a disposed session before recording the outcome and uses the
started attempt to fence late results. Cleanup may settle an exact disposed session
after invalidation and returns a displaced unstarted claim to the due sweep.

Continuation settlement owns progress qualification, exact-attempt notice and
success receipts, and bounded repair. Server supplies the live and stopped
transcript writers and publishes state changes. After acknowledgement, repair
uses only the original episode and attempt with its matching generation, turn
and notice key. A replacement remains with its own dispatcher or turn.

A claim that started nothing owes either a deferral or a hold. If the store refuses
that write, the due operation retains it and retries before the next due read. Each
retry rereads the claim, so a replacement, a disabled policy's cancellation or an
admitted start ends the obligation.

For a refused start after durable admission, Server passes the exact admitted
generation and turn to continuation settlement after any room compensation.
Settlement holds only the matching claimed episode and attempt at its current
revision. If the store rejects the hold, retain the exact refusal and its reason
for bounded periodic settlement retries. Recheck the admitted identity and
progress before each write. Each pass advances past failed writes, and a
committed retry publishes the agent change. Only settlement is retried.
Preserve resume cleanup. Restart retains a committed hold. If the process
exits before the refusal commits, claim recovery holds the admitted attempt
for uncertain delivery. Quota startup recovery recovers claims before running
one bounded notice repair pass. Either phase can fail startup with its own
error context. Server invokes quota recovery in the R76 sequence.

The terminal evidence checkpoint keeps schedule policy for a finished turn in a private
quota operation. It takes normalized evidence that runtime has already correlated, holds
the configuration lock from the policy read through the owner commit and room update, and
derives the episode identity, reset wait, first check and disabled state. Server supplies
that lock, the current selection, room capture retirement and publication. Capture
retirement follows the commit and precedes the fallible room refresh. Without evidence,
the operation re-reads the episode on each bounded conflict retry, sends an admitted
success to continuation settlement and applies the existing resolution or hold otherwise.

**R81 (planned) — Share task controls without sharing authority.** Extend TS-10.R1–R6,
R15, R17–R20, R26–R29, R38, R54–R60 and R63–R65. REST and agent tools call one operation per
Cancel, Retry and Re-arm. Retain stage restrictions and creator or managed-work scoping,
including concealed absence. For Cancel acquire the task-start lock before checking agent
ownership, commit cancellation under it, then unlock before release, result evaluation,
publication and reread. Keep request-scoped HTTP cleanup and existing independent agent cleanup.
Retry retains its assignee gate. Re-arm validates the complete replacement graph. Preserve
their current store guards, detail projection and distinct transport errors.

Keep dispatch, start recovery, assignment preparation, failure propagation, waiter notification
and cleanup together until their cycle can move intact. Preserve serial ready admission and
bounded parallel effects, deferral versus spent attempts, current assignment binding before
provider access, report authority and release after the matching turn. Preserve the atomic
watch and yield decision. A watched change cannot resume the assignment before yield cleanup
releases capacity. A borrowed execution and a task-owned launch or resume retain distinct
cleanup. Keep time and schedule work on R76.

The first ready admission checkpoint kept the bounded scan, capacity cursor and worker
slots separate from Server's reservation planning and start decisions. R88 moves both
into the task package. Server supplies the settings lock, post-commit publication
and guarded execution effects. Shutdown
serializes lifetime cancellation with the admission batch and drains its workers before
returning ownership of the state store.

Task progression owns the settlement of a live start attempt: deferred, failed or
parked. A refused write is retained with its attempt and retried on the starting-task
step of the tick, under the shared task-start lock. The attempt id makes a superseded
retry change and publish nothing, and a genuine failure spend one attempt. A failed
launch whose runtime could not be stopped ends that generation before it settles. An
admission whose read-back failed gives its reservation back.

The private task cleanup operation owns the bounded due pass and settlement of
durable release and yield intents. It rereads under the shared task-start lock,
selects cleanup from the committed claim and outcome, and retains pending effects
through busy deferral or classified failure (TS-10.R19/R28/R35/R48). Server
supplies the generation- and turn-guarded runtime effects and post-commit
publication, ready dispatch and pipeline reconciliation.

**R82 (implemented 2026-12-29) — Keep follow-up publication guarded through commit.** Extend TS-16.R1–R11.
The scoped service owns capture, generation scheduling, origin selection, bounded sidecar work,
retry, result application and Revisit. Keep provider execution isolated under TS-15. Retain
R59 exclusion through publication, including existing idle native head validation and bounded
fallback under the original deadline. State independently checks open item, attempt, expected
revision and cancellation. A stale result cannot replace edits or resolution. Preserve
interrupted-attempt recovery, retained collection identity and replay of a Revisit receipt
before fresh admission. No second launch or delivery on uncertain outcome.

The first checkpoint keeps a private formulation operation in server. It settles sidecar
cleanup and formulation results in state, with lifecycle exclusion through the commit. Server
supplies the captured origin check and idle native-turn guard. A head-only refusal returns the
fresh continuation decision to the same worker, which retains the original deadline and input.

The generation owner commits a scoped capture before signaling
dispatch, couples retry and supersession mutations to the live attempt registry, and fences
interrupted claims on startup. It owns the bounded pending pass, claim recheck and slot release.
The pass cursor moves past a page visited in full and wraps. When a worker ends, or a claim cannot
be read back, an attempt still recorded as running becomes interrupted, with bounded retries if
that write is refused.
Server supplies the isolated execution callback and sequences cleanup reconciliation separately.

The private Revisit receipt operation serializes advancement and discard for each command.
It owns source prompt settlement and recovery from accepted input, and checks durable
post-handshake evidence for the reserved recipient. Server supplies lifecycle-bound launch,
conversation delivery, project-guarded mail commit and post-commit notification. The same
operation owns selection validation, replay, recipient selection and the frozen payload.
Server supplies scoped item and collection lookup and the existing wake eligibility check.
State rechecks selection revisions and overlap in the receipt transaction.

**R83 (implemented 2026-12-29) — Extract submission one command at a time.** Extend TS-03.R74/R99 and
TS-08.R188. Verify actual Go writers against its independently reviewed shared examples before
moving any command. Keep bounded parsing, upload slots, temporary file cleanup and response
writing in HTTP. Preserve pre-parse exclusions and tracked oversize decisions. Return explicit
ownership of newly created assets with the operation outcome even on errors. Release slots on
every exit and remove only untransferred new files. A reply failure cannot undo a transfer.

Submission sequences replay and fingerprint conflicts, recovery source, retention, assignment
routing, wake and runtime admission. State owns the transactional receipts, tracked decisions,
queue and recovery claims. Runtime keeps atomic reserve-or-queue and locked Edit recheck.
Preserve original evidence across queue edits, moved assignment receipts, draft refusal races,
legacy requests, stale hold conflicts and identity-specific rollback. Separate accepted,
refused, released and uncertain results from wire projection. Preserve quota precedence and
promotion of the original receipt. Move Send, promotion, Steer and Send now separately. Require
process-free replay and disposition tests before package extraction. The ordinary Send
checkpoint keeps a private operation in server. It returns the current receipt or typed
refusal, replay status and transfer of newly created files. HTTP retains the upload slot,
file cleanup and final reply. The operation invokes marker retention once a receipt owns
the files, before assignment continuation or runtime admission. When a definite refusal
allows removal of the untouched receipt, HTTP cleans up the files. Runtime still owns
the asynchronous delivery that follows admission.

The promotion checkpoint sequences empty Steer in a private operation. It resolves
the current head, preserves the original input receipt and passes the requested
selectors to runtime. Runtime rechecks the head, revision and legacy single-entry
condition in the claim transaction. HTTP projects the resulting receipt or refusal
and keeps upload-slot and file cleanup ownership.

The typed Steer checkpoint uses a private operation to mint legacy request IDs,
check replay and fingerprint conflicts, and prepare the receipt. It invokes marker
retention after receipt creation and before runtime admission, then uses the same
receipt settlement as promotion. The operation returns file ownership even when
settlement returns an error. HTTP retains upload slots, cleanup, and reply projection.

The Send now checkpoint uses a private operation to resolve exact admission replay
and request conflicts before runtime admission. If the live generation disappears,
the operation checks again for the matching admission before reporting a stale head.
It publishes recovery changes on successful runtime admission and returns the current
original receipt or a typed refusal. HTTP projects the reply. Send now creates no
attachment assets and does not wake a stopped agent.

**R84 (implemented 2026-12-26) — Retain run coordination and workspace ownership.** Keep the existing
`internal/pipeline` manager responsible for reconciliation, stage decisions and output acceptance.
Keep stage work, tasks, optional room, frozen input references and run pointer in one state
transaction. Consume committed judge output idempotently through stage authority, recover a
lost kick without rerunning the judge, and preserve pin checks on deletion. Keep run closure,
descendant cleanup and room Stop obligations recoverable (TS-09, TS-14.R19–R21).

Separate workspace preparation, consent checks, Git verification, removal and reconciliation
from HTTP in a private workspace owner composed by `server.New`. Preserve project versus run
scope, placement and admission recheck. Use R60's held
checkout and nonblocking removal reservation. Check durable users and process identity inside
the reservation before removal. Keep existing setup containment, rollback, missing checkout
recovery and explicit removal semantics (TS-12.R11–R17). Reconcile an interrupted removal
as removed only on proven absence. Otherwise return it to ready for fresh validation and
consent. Lifecycle owns exclusion and process proof. Workspace operations cannot release
a live start's hold or authorize deletion from an empty registry.

### Complete the server package extraction

**R85 (implemented 2026-12-29) — Make four existing owners separate Go packages.** Move the decisions
and private state in R86–R89 to `internal/agentlife`, `internal/rooms`, `internal/tasks`
and `internal/quota` respectively. The compiler must prevent server and peer packages from
accessing their internals. This extends R3, R56 and R75–R84 and supersedes their permission
to finish with these four owners inside server. R90 governs final placement for R82–R83.
Moving a type or wrapping decisions still
made by Server does not complete an extraction. If a move requires a behavior change or
broader redesign, leave that slice open and return the specific conflict for a scope decision.

Keep the existing single process, stores, transactions, locks and their ordering, worker
lifetimes and admission rules. Keep R76–R77 orchestration, construction and transport adapters
in server. Pass existing typed inputs, authenticated caller scope and operation-specific
effects across boundaries. Use concrete types where possible and small functions or
consumer interfaces for host effects. No service imports server, takes its equivalent as
a dependency, exports mutable coordination state or hands callers a raw mutex. Keep
cross-feature policy with its current owner, wired through the existing composition root.
Do not introduce a new scheduler, protocol, shared service framework or persistence layer.

**R86 (implemented 2026-12-29) — Extract execution control under the existing claims.** Move the R56
lifecycle owner, archive and lifecycle gates, registration, claimed start, resume, stop,
replacement, Edit candidate and recovery operations together with their private controls.
Keep one instance by reference. Replace direct gate access with specific operations for
Edit and Fork exclusion, peer Stop handoff, checkout entry and removal, shutdown drain,
Follow-up sidecar admission and result publication. Preserve the same critical sections through handoff or
commit. A separate availability read cannot authorize a later mutation. Keep the claim
through final release even when its holder changes. Preserve R59–R64 nonblocking paths,
generation checks, deferred registration and the distinction between ordinary Stop and
discard. Keep launch input composition and its single builder with the current composer,
runtime process and turn machinery in runtime, and workspace consent and Git under R84.

**R87 (implemented 2026-12-29) — Extract room turns and progression.** Move R79 capture, redaction,
settlement and failure retry, opening slots, opportunity and attempt decisions, setup,
judge progression and room-owned teardown. Keep per-room serialization, the concurrency
limit and missed-work tracking together in the package. A dispatch owes each active room
one visit in request order, so idle rooms neither starve later ones nor cause another pass. Use the existing reserved launch, activation,
exact-turn cancellation and owned-stop effects. Pass the judge identity inputs needed
for reservation without importing a server request type. Keep ordinary and quota admission
on the same room operation. Preserve synchronous sealing, hidden opening order, generation
and turn matching and late-launch cleanup. Pipeline reconciliation and the server's event
and room loops retain their existing order and authority.

**R88 (implemented 2026-12-29) — Extract task decisions and their synchronization.** Move R81 controls,
reservation planning, ready admission, start decisions, assignment preparation and confirmation,
progression, waits, failed-start settlement, recovery and release together with their shared
task-start exclusion, cursors and capacity accounting. Preserve caller authorization under
the current guard, request versus server lifetime, and the locked ordering against settings
changes and shutdown. Keep the dispatch tick in server. Supply execution, publication and
pipeline effects at their existing points. A failed settlement retries only the exact attempt.
Preserve the distinction between borrowed and owned executions and between a deferral and
a spent attempt. Retain a live exit whose interruption did not commit and retry it on
the task tick for its exact agent, generation and cause, rechecking quota ownership.

**R89 (implemented 2026-12-29) — Extract quota policy and episode handling.** Move R80 due selection,
action-key exclusion, manual snapshot and cancellation decisions, eligibility, check and
continuation orchestration, settlement, cleanup and notice repair. Keep HTTP parsing,
buffering and response projection in server. Pass one scoped identity per manual control.
Quota derives the reservation and both snapshot reads from that identity. Verify contention
and exact cancellation through the registered Pipeline Stop route (FS-01.A25–A26).
Pass execution effects, retaining the current policy and configuration lock lifetimes through admission
and commit. Preserve R63's different running and stopped paths, including early unlock
before invalidated-resume discard. Keep provider evidence interpretation in TS-04 and
room and task decisions with their owners. No check or rejected retry can authorize a
second prompt or settle a replacement episode.

**R90 (implemented 2026-12-29) — Decide Follow-ups and submission separately.** Extract R82 into
`internal/followups` and R83 into `internal/submission` unless a concrete dependency
prevents that move within R85. First try the existing guarded effects and test the
operation without Server. In either placement, guard Follow-up sidecar admission separately
from result publication. Acquire the lifecycle guard before the generation guard and
recheck busy state, origin and, for native forks, the provider head at write admission.
Preserve publication exclusion through the origin commit,
bounded interrupted-attempt recovery and Revisit identity. Keep HTTP parsing, temporary
uploads until transfer and response writing in server. Preserve replay, file ownership,
the runtime's locked admission and exact queue and receipt outcomes. For each exception
record the operation, dependency and evidence, why a narrower input or effect fails,
what remains local and the condition for revisiting it. A reference to a server helper
alone is insufficient. Exceptions cannot waive R86–R89.

**R91 (implemented 2026-12-29) — Verify boundaries with each move.** Each extracted package must
run its own Go tests without constructing Server or importing it through test fixtures.
Exercise decisions with controlled effects and real temporary SQLite where persistence
matters. Keep real transport, fake-provider and restart integration coverage at the
appropriate callers. Extend the application import guard and the single-builder,
execution-control, bounded-pass and invocation-order inventories to cover all moved
owners in the same slice. Resolve package and receiver identities where names collide.
Prove that a forbidden dependency, duplicate control path and omitted recovery pass
are detected. Keep the state writer inventory and independent remote route checks.
Verify FS-00.A1 and the corresponding domain checks before retiring displaced code.
No duplicate execution or writes for comparison. Record the final package, exported
operations, tests and remaining server responsibilities for each domain.

## 3. Interfaces & data shapes

**Runtime interface** (`internal/runtime/runtime.go`, minimum surface):
```go
type Runtime interface {
    Start(ctx, spec LaunchSpec) (*Handle, error)
    SendPrompt(ctx, agentID, text string) error
    Cancel(ctx, agentID string) (bool, error)   // false when idle no-op
    Stop(ctx, agentID string) error              // idempotent
    Resume(ctx, spec LaunchSpec, sessionID string) (*Handle, error)
    StartActivation(ctx, agentID, kind string, before func(turnID string) error) (bool, error)
    Permission(ctx, agentID, toolCallID, decision string) error
    Subscribe(agentID string) (<-chan Event, func(), error) // buffered, drop-oldest
    Transcript(agentID string) ([]Event, error)
}
```

`StartActivation` is keyed by stable `agent_id`, accepts only a server-selected activation
kind/instruction, and has a before-side-effect
commit hook (or an equivalent two-phase turn token) so runtime turn arbitration and the kind-owned
durable transition cannot race. The exact Go spelling may follow the implementation, but it must
return whether a turn actually started and must never report success when idle/turn ownership was
lost.

**On-disk layout (source of truth by writer):**
```
~/.chuck/                (0700; $CHUCK_HOME overrides)
  roles/{role}.json      persona: system_prompt + skip_permissions (null=inherit)
  projects/{p}.json      cwd + context_prompt + add_dirs
  pipelines/{id}.json    reusable model-neutral pipeline templates
  backends.json          providers + models + per-model env/keys (version 2)
  config.json            port, default_project/role, skip_permissions, mutes
  layout.json            card order + density + group collapse
  config-sources.json    Claude/Codex bindings + overrides (Phase 7)
  state.db               SQLite — server sole writer (identity, registry, status, messages,
                         activations, pipelines, FTS5)
  sessions/{id}/         Chuck normalized transcript + provider session artifacts
```

**Identity vs session (logical):** `agent_id` stable in `agents`/identity rows; `session_id`, `pid`, `tty` live in the `running` registry row keyed by `agent_id` and are rewritten on each (re)launch.

## 4. Invariants

- **INV §2 — Parallel paths share one helper.** Binds R6/R9: launch/resume/switch WILL drift unless routed through `composeLaunch`/`composeResumeSpec`/`composeSwitchSpec` and the shared field resolvers. Its corollary (permission re-resolution fails closed) governs `resolveSkip` inputs (see TS-05).
- **INV §4 — Create/teardown symmetry.** Binds R6/R8: every artifact created at registration (hook token, MCP session/file, DB row) is torn down by the single `teardownAgentRegistration` on every exit path, generation-scoped, old-before-new.
- **INV §1 — Crossing a boundary resets or republishes derived state.** Binds R7/R8: resume/switch/reconnect must reset or republish state derived from the old identity/connection; the reconcile fallback must not overwrite fresher runtime-derived state.
- **INV §6 — A new runtime joins every existing contract.** Binds R4: a runtime, driver or external execution interface that participates in the agent lifecycle accounts for each §6 contract, including persistence, launch configuration, fan-out/drain, messaging, turn boundaries, reconciliation and teardown.
- **INV §14 — Loopback is not a security boundary.** Binds R2: the bind constraint keeps remote sockets out but is not access control; TS-05 owns the actual boundary.
- **INV §5/§15 — Claim before firing; commit before side effects.** Bind R19–R21: one claim token
  owns each activation transition, and the kind-owned durable attempt/start transition plus ordinary
  turn state precedes wake or provider effects. Channels, status reads, and unread counts cannot
  substitute for that claim.
- **R10 (local invariant) — `state.db` has exactly one writer.** No package other than `internal/state` (driven by the server process) opens the DB for writing. A second writer is a defect regardless of correctness, because D1's safety argument depends on single-writer.

## 5. Deviations & open decisions

- **Conversation journal shipped 2026-10-20 (ASW-1, R39):** `runtime.Journal`/`Journals` own every conversation's
  writer, allocation and ordered publication; the control queue is `runtime.controlQueue`, owned
  by the conversation's journal so every generation shares one FIFO and drainer. When a
  generation's context is cancelled while the queue is full, that generation is shed: none of its
  later observations are delivered (so no consumer settles from a gapped stream) and its exit
  teardown is the cleanup authority, keeping the 256-pending bound through shutdown. One bounded
  deviation remains: a permission request or resolution that fails to commit is not in history.
  The uncommitted request raises the non-transcript `permission_required` notification and is
  held by the server as a derived, never-persisted control projection while the live generation
  still awaits it (TS-03.R73).

- **Mail delivery extension specified:** R31–R33, TS-02.R34 and TS-04.R53 implement the planned
  FS-00.R17 and FS-06.R30–R36 scope and intentionally replace the
  payload-free mail prompt/pull-only requirement associated with R19–R21. Mail remains durable
  source-domain data; a deferred message creates no activation or task continuation. The shared
  prompt boundary supplies bounded mail to an already authorized turn. Scope and retention are
  confirmed in FS-06 §6. These requirements supersede only conflicting mail-send/direct-delivery
  clauses in R19–R21; activation records remain payload-free and at-most-once. No decision remains open.

- **Pipeline replacement:** TS-09.R35–R50 and TS-10.R25–R37 replace R11's direct pipeline
  lifecycle executor with stage tasks and the shared dispatcher when shipped. R19–R24's existing
  activation and lifecycle seams serve both first assignment and same-task continuation; no
  additional provider protocol, daemon, or scheduler is introduced.

- **Execution ownership (R45–R50).** These consolidate how a turn begins and ends,
  how status is chosen, how a plane learns whether it may use an agent and how an agent is
  started. They change no product behavior and leave R19–R21 in force: each domain keeps its own
  durable intent, attempt boundary, retry policy and recovery, and the `activations` table is
  unchanged. Replacing those per-domain protocols with one is recorded in `docs/ideas.md`; a
  design review on 2026-11-14 found it cannot be done without per-domain behavior decisions.

- **Optional terminal drivers are not selectable in the normal UI.** The terminal runtime itself is
  installed by `internal/server` and xterm is usable; tmux/iTerm2 APIs/capabilities exist but the UI
  has no driver picker (FS-07).
- **Detached federation import is.** `detach=true` returns `501`; TS-07.R11 owns the
  future materialization boundary.
- **Full env inheritance is deliberate.** Child agents inherit `os.Environ()` minus adapter strip
  keys, then composed overrides. TS-05.R8 owns the security/compatibility tradeoff.

## 6. Traceability

- Operator client boundary (R38): `internal/cli/operator_client.go`, `operator_follow.go`,
  the `operator_*` command families and `operator_process_test.go`; server routes and service
  owners remain unchanged.
- Planned launch support (R36): `internal/backend/adapter.go`, the shared Terminal gate in
  `internal/server/terminal.go`, `internal/config/validate.go`, and the FS-09.A30–A32 consumers
  in `ui/src/features/{launch,settings}/` and `ui/src/components/grid/CardContextMenu.tsx`;
  response shape is owned by TS-03.R47.
- Bind/loopback: `internal/server/bind.go` (`BindHost`, `assertLoopback`); `internal/server/security.go`.
- Runtime abstraction + dispatch: `internal/runtime/runtime.go` (`Runtime`), `internal/runtime/registry.go` (`byIface`, `handleAgentExit`, `SetExitHook`).
- Composition seam: `internal/server/launch.go` (`composeLaunch`, `resolveSkip`, `expandAddDirs`, `composeEnv`), `resume.go` (`composeResumeSpec`), `switch.go` (`composeSwitchSpec`).
- Lifecycle owner (R56): `internal/server/agent_lifecycle.go` (`agentLifecycle`), `lifecycle_*.go`, `messaging_registration.go`, `terminal_recovery.go`; `TestExecutionControlHasOneOwner`.
- Sole-writer state: `internal/state/*`, token validation in `internal/state/manager.go`, reconcile
  fallback `internal/server/reconcile.go`.
- Event flow: `internal/server/hook.go`, `internal/server/sse.go`, `internal/bus/bus.go` (`SubscribeWithSnapshot`).
- Browser-local chat drafts (R17): one feature-local UI store consumed by
  `ui/src/components/chat/Composer.tsx` and discarded from `ui/src/api/sse.ts`'s existing removed
  branch; component/store/SSE tests cover restore, pruning, send outcomes, malformed storage, and
  deletion cleanup.
- Activation plane (R18–R21): `internal/state/activations.go`, the server activation executor,
  runtime turn-start arbitration, and mail/wake integration tests.
- Context plane (R22–R23): `internal/contextref`, durable rows in `internal/state`, the
  shared `internal/transcript.ProjectEvent` seam plus skipped-record diagnostics, the existing
  `internal/messaging` authority, and separation/coverage named by FS-15.A1/A5/A6.
- Archive transition gate: `internal/server/archive_gate.go`, `archive_actions.go`, and
  `archive_gate_test.go` (project reservation and agent/project transition barriers).
- Model catalog autosync: `internal/config/{codexmodels,claudemodels,modelautosync}.go`,
  invoked after seeding by `internal/cli/dashboard.go` (R14).
- Dashboard process logging: `newDashboardLogger` and the scoped process-default logger in
  `internal/cli/dashboard.go` (R15), with mode/append/sink regressions in `internal/cli/cli_test.go`.
- Regression anchors: `TestSwitchRuntimeKeepsTargetRegistration`, `TestCrashTearsDownAgentRegistration`, `TestSessionParamsOmitModelWhenInherited`.
- **Steering lifecycle (R30):** `internal/runtime/chat.go` keeps injected
  and host-owned fallback turns on the ordinary turn gate; `internal/runtime/queue_steer_test.go`
  and the fake ACP completion-race scenario prove one owner and one terminal path.
- Planned agent-facing knowledge package and lifecycle overlay: TS-11, which extends the R6/R9
  composition seam without changing frozen user configuration.
