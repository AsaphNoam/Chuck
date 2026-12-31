# TS-03 — HTTP, SSE & WebSocket API

**Status:** Partial
**Code:** `internal/server`, `ui/src/api`
**Absorbed:** [`agent-dashboard-prd.md`](../../archive/agent-dashboard-prd.md) API sections and the [phase archive manifest](../../archive/phases/README.md)

## 1. Scope

This spec owns the local HTTP surface: routing, JSON conventions, status/error policy, the global
Server-Sent Events (SSE) stream, and the terminal WebSocket upgrade. Feature specs own the meaning
of each operation; protocol-specific authentication and payload details are in TS-04 and TS-05.

## 2. Design & constraints

**R1 — One loopback API serves UI and integrations.** The Go server owns `/api/*`, `/mcp`, the
terminal WebSocket, and the embedded single-page application on the same loopback listener. API
routes never fall through to the SPA; unknown `/api/*` paths return JSON `404`.

**R2 — Routes are method-specific.** Unsupported methods produce `405`; successful creates use
`201`, successful reads/updates use `200`, and successful deletes may use `204`. JSON input is
decoded once and validated before disk/process work. A shared request-body byte limit is not yet
installed across handlers (see §5).

**R3 — Structured errors are stable at new boundaries.** New or changed endpoints return
`{"error":{"code":"<stable_code>","message":"<safe text>","details":...}}` through the shared
API-error writer. Field validation may return the established
`{"error":"validation_failed","errors":[...]}` shape. Internal errors and secrets are not echoed.

**R4 — Legacy envelopes remain accepted behavior.** Some early read/config endpoints still return
flat `{"error":"message"}` bodies. They may be standardized only with an explicit compatibility
delta; clients must not assume every existing endpoint already uses R3.

**R5 — The route inventory is authoritative and complete.** The current families are:

| Family | Routes |
|---|---|
| Health/live state | `GET /api/health`, `GET /api/sessions`, `GET /api/sessions/{id}`, `GET /api/events`, `GET /api/capabilities`, `POST /api/diagnostics/browser` (R92) |
| Lifecycle/chat | `POST /api/sessions`, `prompt`, `cancel`, `stop`, `archive`, `restore`, `rename`, `opened` (R101), `identity`, `permission`, `background-task-stop`, `clone`, `resume`, `switch-runtime`, `annotations`; transcript read |
| Config | role/project CRUD and project `archive`/`restore`; `GET/PUT /api/backends`, `/api/config`, `/api/layout`; `POST /api/directory-picker` |
| Archive/tracking | `GET /api/archive`, `GET /api/archive/projects/{project}`, session files/commands/messages |
| Composer autocomplete | session-scoped file search and available-command snapshot reads |
| Coordination | `POST /api/projects/{project}/groups/stop|archive` with `{group}`, `POST /api/projects/{project}/groups/rename` with `{group, to}` (R98; desktop-only), `/mcp` GET/POST/DELETE |
| Dependent work | `GET/POST /api/tasks`, `GET/DELETE /api/tasks/{id}`, task `cancel`/`result`/`retry`/`rearm`; `POST /api/signals`; `GET/POST /api/schedules`, `GET/PUT/DELETE /api/schedules/{id}`, schedule `pause`/`resume` (TS-10.R60; desktop-only, phone-denied) |
| Federation | config-source list, preview, bind, refresh, delete |
| Producers/terminal | `POST /api/hook`, terminal WebSocket |

Adding, removing, or changing a route requires a TS-03 delta plus the owning FS/TS delta.

**R6 — Collection responses use arrays, never null.** Empty sessions, archive results, transcript
events, tracked files/commands, messages, bindings, candidates, and validation errors serialize as
`[]` where their schema is a list.

On loopback, `GET /api/sessions?view=state` returns a compact list of non-archived
conversations from the live state snapshot, with `agent_id`, `name` and `state`.
Stopped conversations have state `stopped`. The existing unqualified session list retains
its running-only response shape.

**R7 — The global SSE stream is snapshot-then-live and shared across browser tabs.** `GET
/api/events` atomically subscribes and captures the current agent snapshot, emits the hydration
burst, then live events. A `hydrated` boundary lets the client prune absent agents. Periodic `ping`
supports liveness; reconnect starts a new hydration generation. Dashboard tabs from one browser
origin share one underlying stream so long-lived SSE requests cannot consume the origin's HTTP/1.x
connection pool and block REST requests. Attaching a tab does not restart that shared stream: the
worker retains the latest `state_update` row per agent plus the `hydrated` boundary and replays them
to the joining tab alone, so the newcomer gets a complete hydration generation while every other tab
keeps its own uninterrupted. Restarting the stream instead made the cost of opening the dashboard
grow with the square of the tab count — each reopen gave every tab a fresh hydration, a transcript
refetch, and a full round of query invalidation, and dropped live deltas for all of them during the
reopen window — on exactly the multi-tab workload sharing exists to make fast. The retained snapshot
is one row per live agent, overwritten in place and deleted on removal, so it is bounded by the
agent set rather than by stream traffic, and it is discarded on every new stream open because it is
derived from the generation that produced it (INV §1). A tab that leaves says so, and the worker
drops its port; the shared stream is closed when the last port leaves (INV §4). Sharing is
best-effort: a tab whose browser cannot construct the shared stream, whose worker script does not
load, or whose worker sends nothing through its port before the first stream open within the
liveness window falls back to its own direct `/api/events` connection for the rest of the session,
so live updates are never silently lost. Any worker port message, including an error reported while
its underlying stream retries, proves the worker is alive and keeps the tab on the shared reconnect
path through a server outage. That tab counts against the origin's connection pool again.

**R8 — SSE event types are versioned by payload contract.** Current types include `state_update`,
`new_message`, `notification`, `config_source_update`, `pipeline_update`, `task_update`, `hydrated`,
`ping`, the live-only `runtime_activity` (R44), and `message_recency`, which carries a chat's
conversation message time in the envelope's `last_message_at` (TS-08.R118). Unknown event types
are ignored by clients. Producers publish only after authoritative state is committed.

**R9 — Slow subscribers cannot block the server.** Bus/subscription buffers are bounded (256
events per subscriber). A full buffer drops its oldest event, and an `/api/events` stream that has
dropped any event ends instead of continuing with pings. The browser's reconnect receives a fresh
snapshot and `hydrated` marker, and every reopen refetches the open transcripts and the task,
pipeline run list/detail, proposal, room and remote queries an event could have changed. Shutdown
cancels request contexts so open SSE streams do not hold the server past its grace period.

**R10 — WebSocket upgrade is route-specific.** Only
`GET /api/sessions/{id}/terminal/ws` upgrades. Pre-upgrade errors are JSON; an agent without an
xterm PTY bridge receives a normal not-found response rather than a half-open socket.

**R12** — Existing project read/create/update response shapes gain the server-computed,
read-only `resource_dir` absolute-path string. It is computed from the response project's immutable
id, is not stored in `projects/{id}.json`, and any client-supplied value is ignored. `DELETE
/api/projects/{id}` remains `204`; before issuing it, Settings uses the read-only value to state
that the resource directory will be retained. The server schema, TypeScript schema, mocks, and
Settings copy stay in lockstep; no resource-content route or SSE event is added.

**R14 — Annotation batch endpoint.** `POST /api/sessions/{id}/annotations` accepts one
batch — annotations, optional overall instruction, and a target of kind `self` or `agent` (with
`agent_id`); the new-task flow is UI composition over the existing launch route plus an `agent`
target. The new-task flow first calls `POST /api/sessions/{id}/annotations/validate` with the same
batch shape; this read-only preflight validates the batch and mail size with the delivery handler's
validators and verifies the chat source, returning `200` or the ordinary structured error without
creating an agent or annotation event. Input is validated per FS-13.R11 before any disk or process
work; the whole target is then
validated and its delivery payload composed before the durable source annotation event is appended,
and only then is the batch delivered (INV §15, FS-13.R5) — a `500` therefore never reports a failure
the retry would deliver twice. Success returns `202`
with the appended annotation event's `seq`, and a `self` target additionally mirrors the prompt
route's acceptance. Errors use the R3 structured envelope; list fields serialize as arrays (R6).
One shared annotation-block renderer composes the agent-visible content for both prompt-turn and
mail delivery (INV §2). No new SSE event type is added: the annotation event reaches clients as an
ordinary `new_message` and mail indicators reuse existing `state_update` publication (R8). The UI
schema ships in lockstep (R11).

**R15 — Onboarding readiness reuses the backend-save contract.** **Check again** submits
the existing normalized backend document to `PUT /api/backends` and consumes its existing bounded
`credentials` result. It adds no auth/login route, WebSocket, SSE event, long-lived HTTP request, or
server-started sign-in process.

**R16 — Pipelines add one conventional local REST family.** The route inventory gains
template list/create/validate and item read/update/delete under `/api/pipelines`; run list/start and
item read/delete under `/api/pipeline-runs`; a pending-proposal list at
`GET /api/pipeline-proposals`; and method-specific `continue`, `retry`, and `stop` actions on a run.
Start accepts a caller-generated request id and returns the original run for an exact idempotent
replay; reuse with different content is `409`. Invalid templates/run values are field-addressed R3
errors, stale run revisions are `409`, active-run deletion is `409`, creates are `201`, and successful
deletes are `204`. Collection/detail payloads, TypeScript schemas, and mocks ship together under
R6/R11; TS-09 owns their feature-specific fields.

**R17 — Pipeline live state uses summary SSE plus refetch.** `pipeline_update` is added to
the versioned SSE vocabulary after its authoritative SQLite commit. Its bounded payload contains run
id, monotonic revision, state, current stage/agent, and attention reason; clients ignore stale
revisions and refetch run detail for attempts/results/values. Existing `notification` events carry
pipeline needs-attention/completed categories through the ordinary mute path. Reconnect hydrates
pipeline lists through REST rather than replaying an unbounded event log.

**R18 — Archive responses expose effective search capability.** Every `GET /api/archive` and
`GET /api/archive/projects/{project}` response includes
`search_mode:"full_text"|"metadata"`, derived from the current SQLite connection rather than the
build command or a UI assumption. This field is present for listing, successful search, and empty
pages so the Archive UI can keep its search promise honest (FS-05.R30/R36).

**R19 — Effort is an optional field on existing routes, never a new one.**
`POST /api/sessions` and `POST /api/sessions/{id}/switch-runtime` accept an optional `effort`
alongside `backend`/`model`; omitting it preserves today's request and response bytes exactly, so no
existing client changes. `GET /api/backends` and `PUT /api/backends` carry each model's `efforts` and
`default_effort`; `efforts` marshals as `[]` and never `null` for a model that declares none, and the
UI defends with `?? []` at first touch (INV §11 — the exact shape that twice broke this surface).
Session and agent responses report the resolved `effort` as a plain string, empty when none resolved.
Validation failures use the existing shared field-error envelope: an undeclared level, a
`default_effort` outside `efforts`, a declared level on a backend type with no effort mechanism, and a
bracketed provider model string each name their field and reason rather than returning a bare 400
(INV §8 — the class the onboarding `HTTP 400` findings came from). No new route is added, so every
path continues to inherit the `localOnly` guard unchanged (INV §14).

**R37 — Fast mode is an optional field on existing routes plus exactly one
new action route.** `POST /api/sessions` accepts an optional boolean `fast` alongside
`backend`/`model`/`effort`; omitting it preserves today's request and response bytes exactly, so no
existing client changes. `POST /api/sessions/{id}/switch-runtime` does **not** accept it and ignores
it if sent, because fast mode is not part of the switch tuple (FS-09.R56). `GET /api/backends` and
`PUT /api/backends` carry each model's `fast` as a plain boolean that marshals as `false` and never
`null` (INV §11 — the same shape rule `efforts` follows in R19). Session and agent responses report
the **applied** `fast` as a plain boolean, and the task and pipeline run-start bodies carry the
**requested** one; the two are different fields with different meanings and are never conflated
(INV §3).

Changing a live session setting on a running agent is one new route,
`POST /api/sessions/{id}/session-config`, accepting an optional boolean `fast` and an optional string
`effort` and applying what is present. One route rather than two because both settings travel the
same adapter call, in the same order-sensitive helper (TS-04.R47), and splitting them would spell
that call twice (INV §2). It follows the shape of the eight existing `POST /api/sessions/{id}/…`
action routes rather than overloading switch-runtime or inventing a general agent-mutation route
(R20's rule), and returns the agent's applied settings. Its failures use the shared field-error
envelope with the existing codes: the agent not running, the agent's model declaring no capability
for the requested setting, the live session not advertising the option, and a provider-rejected
effort are each a distinct typed reason a person can act on, not a bare 400 or a generic 500
(INV §8). Effort keeps its fail-closed posture here — a rejected effort changes nothing and returns
the error — while an unavailable fast mode resolves to off, matching FS-09.R55 rather than inventing
a third behavior for the live path. Being a new route under `/api/`, it inherits the `localOnly`
guard unchanged (INV §14). Success republishes the agent so every connected client and the dashboard
card converge without a refetch, exactly as rename and identity do (INV §1).

The route takes the **shared exclusive per-agent lifecycle claim** (TS-01.R16) across its whole
read → apply → persist window, and returns the same `conflict` envelope stop, resume, and switch
runtime return when another transition owns the agent. The runtime call alone serializes only while
it holds the agent's own lock, so without the claim two concurrent changes could reach the provider
in one order and commit their durable writes in the other, and a change overlapping a switch could
commit against a runtime generation that no longer exists (INV §1, INV §5).

Because the settings reach the provider **one at a time** in the order TS-04.R47 imposes, a combined
request can apply its first setting and then fail on its second. The route reconciles against what
actually applied and persists that **before** returning the failure, rather than reporting the whole
request as a no-op: the earlier setting is already live on the provider and the next turn will use
it, so leaving the old value stored would make the response, the agent, the session snapshot, the
archive, and the next resume all disagree with the running provider (INV §15). The response body on
failure is the error envelope; the applied state reaches clients through the agent republication.

Each provider call is bounded to 30 seconds (a shorter caller deadline wins), independent of the
browser request's lifetime, and never holds the runtime's per-agent lock, so streamed output,
permission requests and Stop keep flowing while a setting is in flight during a turn. A call that
times out or loses its reply is **unconfirmed**, not rejected: the provider may already run the new
value. The route keeps the last confirmed stored values, persists any earlier setting that was
confirmed, and returns the upstream-failure envelope telling the person the effective value is
unknown and that Stop and Resume reapplies the saved settings. It never silently retries an
uncertain setting, and a confirmation is folded into the session's advertisement only while the same
runtime generation is still live.

`POST /api/sessions/{id}/switch-runtime` keeps accepting `effort` with unchanged semantics, so no
existing client changes and a combined backend/model/effort switch stays one request. An effort-only
switch still restarts the process; that redundancy is retained deliberately rather than narrowed,
because removing a shipped request field is a compatibility break and the chat header no longer uses
that path for effort anyway (FS-03.R47).

**R38 — Queueing changes the prompt route's outcome, not its shape.**
`POST /api/sessions/{id}/prompt` stops returning `409 conflict` for a busy chat agent and returns the
same `202 {accepted, agent_id}` it returns today, with fields naming whether the message was sent or
held and the last transcript sequence at acceptance, so a client can render and match pending state
without inferring it from agent status or prompt text alone. `delivery: "queued"` (shipped
2026-10-30) means the message was accepted and retained for the agent's waiting assignment, whose
continuation delivers it (TS-10.R29); it is not yet in the transcript. `GET` on the same prompt resource
returns the live held text and sequence boundary for browser rehydration. No new path
and no request-body change: the route is already the person's path and the agent-facing callers reach
the runtime in-process (TS-01.R29), so person-only holding needs no authorization concept, only the
existing route boundary. Withdrawing the held message is `DELETE` on the same path, which is the
resource-shaped spelling of the one operation the hold adds; it is a no-op returning the same body
when nothing is held, so a double-withdraw is not an error (INV §8).

The `409` remains reachable and meaningful: a terminal agent, and any caller reaching the runtime
without the hold capability, still receive it. Clients that today treat `409` as "retry later" keep
working — they simply stop seeing it on the chat path.

**R39 — Steer is its own route because it is its own operation, and its
availability travels on the agent.** Send and Steer are two deliberate actions with two meanings
(FS-03.R50), so Steer is `POST /api/sessions/{id}/steer` with the same `{text}` body as the prompt
route, not a mode flag on it: overloading one route would make a client's intent — "after this turn"
versus "into this turn" — a parameter the server could silently reinterpret. It returns `202 {accepted,
agent_id, outcome}` where `outcome` is `steered` when the adapter injected into the running turn and
`new_turn` when the turn had already ended and Chuck accepted the text for a fresh host-owned
turn, so the client reports which happened instead of inferring it from transcript timing
(TS-04.R49/R51). An empty `text` steers the
message currently held for that agent and is the only way to send one, so promoting a held message is
a single server-side take-and-deliver rather than a client-side withdraw-then-steer that could drop
the text between two requests; an empty `text` with nothing held is `409 conflict`. A runtime that does
not advertise steering is `409 conflict` — the route exists on every chat agent because capability is a
property of the live session, not of the URL — and an adapter refusal (content the current model
cannot accept) surfaces as `500 internal` carrying the adapter's own reason, never as a silent
downgrade to a queue.

Clients learn the capability the same way they learn fast-mode availability: `steering_available`
joins the agent payload from the live session's row (TS-02.R31) and every `state_update` carries it,
so no client polls a capability endpoint and a stopped agent reports `false` (INV §2).

**R20.** Project and agent archive use explicit action routes rather than overloading
ordinary project replacement or Stop: `POST /api/projects/{project}/archive`, `POST
/api/projects/{project}/restore`, `POST /api/sessions/{id}/archive`, and `POST
/api/sessions/{id}/restore`. Project archive returns the updated project plus stopped/archived agent
ids only after its warning-confirmed stop/archive work completes; individual agent archive stops a
running agent and archives it without a confirmation field. All actions return R3 errors: unknown
ids are `404`; Resume of an archived agent under an active project is `409 agent_archived`; a launch,
resume, agent restore, pipeline start/control, or builder launch targeting an archived project is
`409 project_archived`; a process-start request arriving while project archival holds its exclusive
claim is retryable `409 project_archiving`; and an invalid competing agent transition is `409
agent_archiving` or the existing `409 conflict` where no more specific code applies. Resume, Switch
runtime, agent restore, and pipeline start/control read the project definition to detect the archived
state; a read failure other than `ErrNotFound` (a corrupt file or an I/O/permission error) fails
closed with `500 internal` rather than proceeding as active, because the unreadable definition may
record the project archived, while `ErrNotFound` is treated as an unavailable-but-active project and
agent archive proceeds regardless. `GET
/api/projects` and project create/update responses add `archived`; agent/session responses and every
`state_update` include `archived`. `GET /api/archive` changes from a flat list to paginated project
groups, and `GET /api/archive/projects/{project}` pages that group's agent rows. FS-05.R36 owns the
group-versus-agent totals, ordering, `q`/`active` corpus, and pagination semantics. A group contains
its durable project id, current title/color when configured, `project_status` (`active`, `archived`,
or `missing`), and `archived_agent_count`; its agent rows retain the existing archive metadata/search
fields plus `archived`. No new SSE type is added: committed agent archive changes publish ordinary
full `state_update` payloads, and project mutations invalidate/refetch the existing project catalog.

**R21 — Appearance extends the existing config route only.** `GET /api/config`
adds optional string `appearance_skin` and optional `appearance_skin_warning`; `PUT /api/config`
accepts `appearance_skin` in its existing partial-merge body. Omission preserves the stored choice;
empty string selects Core and `sky-grove` selects the built-in skin, while another submitted id
returns the existing field-validation envelope naming `appearance_skin` and writes nothing. The
Core write omits the optional field from the rewritten document. `GET` returns the raw stored id and
omits `appearance_skin_warning` for empty/known values; an unknown hand-edited id is returned with
`appearance_skin_warning:"unsupported"`, and the existing corrupt-config fallback returns Core with
`appearance_skin_warning:"config_unreadable"`. An ordinary read failure remains the existing API
error and the client renders Core while Settings surfaces that query error. No appearance route,
SSE event, cache-control rule, or skin-content response is added. The TypeScript schema accepts
unknown read strings long enough to fall back safely, recognizes only the two warning codes, and the
Go/frontend/manifest supported-id sets have a lockstep regression (R11).

**R45 (shipped 2026-09-23) — Studio is one additional value on the existing config route.**
`PUT /api/config` accepts `appearance_skin: "studio"` with R21's partial-merge and validation
behavior; `GET /api/config` returns that id without an `appearance_skin_warning`. This supersedes
R21's two-value supported set, not its omission, empty-Core, unsupported-write, unknown-read,
unreadable-config, or error-envelope semantics. No new route, response field, SSE event, or skin
asset response is added. The Go/frontend/manifest lockstep regression includes all three
effective appearances (FS-12.R42/A18, TS-08.R61).

**R77 (shipped 2026-10-31) — Boring Night is one more value on the config route.**
`PUT /api/config` accepts `appearance_skin: "boring-night"` and `GET /api/config` returns it
without a warning, with R45's semantics otherwise unchanged; the lockstep regression covers all
four effective appearances (FS-12.R72, TS-08.R151).

**R46 — Remote control adds a route family and one SSE event.** A **Remote** family joins
R5's inventory: loopback-only `GET/PUT /api/remote`, `POST /api/remote/pairings`,
`POST /api/remote/pairings/{id}/allow|decline`, `GET /api/remote/devices`, and
`PATCH|DELETE /api/remote/devices/{id}`; tailnet-only `POST /api/remote/pair`,
`GET /api/remote/pair/{pending_id}`, `GET /api/remote/home`, `GET|PATCH|DELETE /api/remote/self`, and
`PUT|DELETE /api/remote/self/push`. The loopback stream gains `remote_update` (TS-13.R3); the
tailnet stream never emits it. On the tailnet listener every existing route is subject to
TS-13.R5's allowlist and answers `404 remote_route_not_available` when absent from it. All new
routes use R3's structured errors, and shapes are defined in TS-13 §3.

**R22** — Configuration-source routes describe backend-global bindings. `GET
/api/config-sources` has no required project query and returns candidates/bindings for the global
surface; `project` becomes optional on preview/refresh/delete, where omission means user-level
preview or refresh and an explicit project retains the existing resolver-compatible behavior. A
persisted binding is never project-scoped: a later launch still resolves with its actual project
under TS-07.R2/R4. `PUT /api/config-sources/{backend_id}` adds optional
`enable_model_sync:boolean`; the normal Settings connection sends `true`, while existing preview,
override, and compatibility callers retain their current bytes and behavior when it is omitted.
On a successful enabled bind, the response adds non-secret `model_sync_enabled:true` and
`models_added:<non-negative integer>` alongside the binding view; the `GET /api/backends` refetch
is the authoritative resulting catalog. The request/response schemas, mocks, query keys, and source
SSE invalidation change in lockstep under R11/R13. All routes remain under the existing `localOnly`
guard; no new configuration-source endpoint or provider credential transport is introduced.

Antigravity uses the same routes under TS-07.R20–R24. Antigravity preview
names a saved `backend_id`. For Antigravity, the source PUT body has two explicit forms:

- `{operation:"connect",preview_token:<token>}` confirms or renews source approval.
- `{operation:"set_model_override",binding_revision:<revision>,model:<provider-id|null>}`
  changes only the override on the current binding. An explicit null resets it.

Reject missing, mixed or unsupported fields and intents. The redacted binding view supplies an
opaque `binding_revision` for conditional edits. A stale revision or a consent token for a retired
backend incarnation returns `409 approval_required` with reload or new-preview guidance,
respectively. Preview and refresh supply the allowlisted report, and a failed refresh supplies
typed repair detail owned by the current binding. Existing paired-phone route authorization applies.

In the existing desktop chat Launch request, the bound Antigravity picker includes
`config_source_revision` from the binding view. **Use connected configuration** omits `model`.
A deliberate catalog selection sends its existing catalog key in `model`, including when it is
the default key. The server checks the supplied revision against the current binding at admission
and refuses a stale selection with `409 approval_required`; it must not fall through to unbound
Launch. Existing callers that omit the revision retain normal current-authority resolution.

**R23** — `POST /api/backends` is an item-scoped create operation and the only route
added by this change. Its body is
`{backend_id:<valid-id>,name:<display-name>,type:<backend-type>,connect_native_configuration?:boolean}`.
The server builds the type's canonical starter backend/model from the same authority as fresh-home
seeding, applies the submitted display name, validates the id and complete prospective catalog, and
inserts only that entry into the current durable catalog. It never accepts or writes the browser's
whole-catalog draft. An empty catalog makes the new entry default; otherwise the existing default is
preserved. Invalid input, unsupported native connection for OpenCode or Antigravity, or the initial
catalog write failing returns R3/field errors and creates nothing. Reusing an id with a different
requested name or type is `409 backend_exists`; replaying the same id/name/type is idempotent even if
an earlier connection attempt already added models or enabled autosync. It returns the same backend
and may safely continue/return the requested connection result. The first create returns `201`; an
exact replay may return `200`.

For Claude/Codex with `connect_native_configuration:true`, the server first makes the backend
durable, then orchestrates TS-07.R16's standard auto-root, user-level, Linked preview/token/bind with
`enable_model_sync:true`; the request accepts no project, root, profile, claims, or mode. Success
returns `{backend_id,backend,connection}` with `connection.status:"connected"`, the ordinary redacted
binding, `model_sync_enabled:true`, and `models_added`. If creation succeeds but discovery, preview,
consent, validation, catalog/source persistence, or bind fails, creation still returns success with
the saved backend and
`connection:{status:"unbound",error:{code,message,details?}}`; no binding, installed generation, or
source-update event is claimed. The nested error uses R3's safe vocabulary and tells the client that
the ordinary connection action is retryable. Create-only omits `connection`. Existing
`GET /api/backends` returns the current document's strong `ETag`; `PUT /api/backends` remains the
complete-document editing operation and requires that value in `If-Match`. A changed catalog returns
R3's `409 backend_catalog_changed` response and preserves the submitted browser draft for reload or
reconciliation. A successful POST/PUT response returns the resulting `ETag`. POST/PUT/source-bind
mutations share TS-07.R17's catalog lock; schemas, mocks, backend/source query invalidation, and
error display ship together under R11/R13.

**R24 — Composer autocomplete uses two session-scoped reads.** `GET
/api/sessions/{id}/file-search?q=<text>` resolves the known chat session's working directory on the
server and returns `{agent_id,files:[<relative-path>]}`. The query is decoded as text, never joined
as a caller-chosen path. Results are relative, slash-separated, deterministically ranked by simple
case-insensitive basename/path matches, and capped at 50. The inventory uses Git's tracked,
untracked, and effective-ignore view when the directory is in a Git worktree; otherwise a bounded
filesystem walk is used. Neither path follows directory symlinks or traverses `.git`, and canonical
containment is checked before a result is returned.

`GET /api/sessions/{id}/available-commands` returns
`{agent_id,commands:[{name,description,input_hint?}]}` from TS-04.R24's latest in-memory snapshot.
It does not ask the adapter to refresh and creates no persisted row or transcript event. Both lists
obey R6. An unknown agent is `404`; an existing stopped or non-chat agent uses the shared typed
runtime/conflict error. Both rejections require a genuinely absent row: a storage failure reading
either the identity record or the running record is surfaced as such, never reported as an unknown or
a stopped agent (INV §7). Search, Git, traversal, or
command-source unavailability returns the safe
R3 error/empty shape required by FS-03.R32 and never affects the prompt route. The TypeScript client,
mocks, and component consumers ship with both handlers under R11.

**R25 — The prompt route wakes a stopped wakeable chat agent synchronously.** When
`POST /api/sessions/{id}/prompt` finds no live runtime handle for an existing chat agent that
FS-01.R33 can wake, the handler invokes the shared wake helper (TS-01.R16) inside the same request
— bounded by TS-04.R22's per-stage ACP deadlines — and then delivers the prompt to the woken
session. The route inventory (R5), request/response shapes, and success status are unchanged; the
request simply carries the resume latency. Failure mapping: an agent the wake gates exclude keeps
today's `404`/typed errors; a failed wake returns the typed resume error the explicit resume route
would return; losing TS-01.R16's shared exclusive lifecycle claim returns the existing `409`
conflict, which the client may retry. A wake gate that cannot be **evaluated** — the candidacy query
fails, or the project definition is unreadable — returns the typed internal error rather than the
gate-excluded `404` (FS-01.R33, INV §7): "the gate said no" and "the gate could not be read" are
different answers, and only the first is an ordinary rejection. `POST /api/sessions/{id}/stop`
takes the same claim and returns `409` while a resume or wake owns the agent (FS-01.R34).
The desktop header passes `expected_generation` as a query parameter, captured from the live
`state_update.generation` when opening confirmation (FS-03.R62). The field is omitted when no
running generation is known. A guarded Stop returns `409` if another lifecycle transition
owns the claim (including Edit) or the current generation differs from the request. For a
running row retained across restart, Stop compares its generation and applies the usual
orphan process-identity check (FS-01.R54).
The claim and comparison precede all Stop effects. Requests without the parameter keep
the ordinary agent-ID Stop behavior (FS-01.R6).

**R26 — Directory browsing is one synchronous local action.** `POST
/api/directory-picker` accepts no caller-chosen filesystem path and invokes the standard macOS folder
panel through the fixed system executable `/usr/bin/osascript`, using fixed script text and direct
arguments rather than a shell. One process-wide non-blocking claim allows at most one open picker;
a concurrent request receives the R3 `409 directory_picker_busy` error instead of queueing or
opening another panel. Selection is verified as an existing absolute directory and returns
`200 {"path":"<absolute-path>"}`. User cancellation returns `204` with no error and no path.
A server that is not running on macOS answers as a launch failure without starting any process.
Launch failure, invalid output, or a selected path that cannot be verified returns the safe R3
`500 directory_picker_failed` error without exposing script stderr or a filesystem path.

The handler holds only the request and picker subprocess until selection/cancel, terminates the
subprocess if the request context or server shuts down, and releases the claim on every outcome. It
does not enumerate directories, read directory contents, publish SSE, or persist anything; the
existing project mutation remains the sole configuration write. The route is in R5's Config family,
inherits the whole-mux `localOnly` guard, and ships with its TypeScript client and form consumers in
lockstep (R11). Tests replace the command boundary with a deterministic fake; they never open a real
panel.

**R27 — Group actions do not return a partial lifecycle-conflict result.** The project-scoped
routes in R57–R58 take TS-01.R16's exclusive lifecycle claim for every snapshot member before
changing any. A busy member releases every reservation and returns R3's `409 conflict` with no
member effect. After execution begins, R57's ordered per-member results explain partial failures.
R57 supersedes this requirement's original global release route and response shape.

- **R28** — The route inventory gains task creation, listing, and detail; cancel, retry,
  re-arm, and delete; a person-recorded task result (FS-16.R22); a project-scoped signal fire; and the
  task concurrency budget on the existing settings surface (FS-04.R43). All use the shared error envelope (R3) and
  serialize empty collections as `[]` (R6). `task_update` joins the versioned SSE vocabulary and is
  published only after its authoritative commit (R8), carrying a bounded `{task_id, revision, state,
  outcome, attention_reason}` payload; clients ignore stale revisions and refetch detail over REST,
  and reconnect hydrates the Tasks view through REST rather than replaying an event log, as R17
  established for `pipeline_update`. Shapes are specified in TS-10.

- **R29** — **The run detail response gains one additive, bounded agent-summary
  block; no route is added, removed, or renamed.** `GET /api/pipeline-runs/{id}` keeps every field it
  returns today and adds `agents_by_attempt`, one entry per attempt keyed by `attempt_id`
  (FS-14.R39, TS-09.R28). Each entry carries one `stage_agent` summary and `delegated_agents` plus
  `delegated_total`, and `delegated_running_count`. An agent summary contains `agent_id`, `name`,
  `running`, `state`, `preview`, `route`, and `available`; a delegated item contains that summary
  plus the originating task's `task_id`, `display_name`, `task_state`, and `outcome`. `preview` is human
  text capped at the existing agent-card preview bound. No instruction text, task arm, or attachment
  is included.

  The delegated list is capped at 20 per attempt, newest first, and its true total plus distinct
  running-agent count are reported so a truncated row is stated rather than silently short. Missing
  stage-agent ids produce `stage_agent:null`; a retained assigned task whose agent identity/status is missing retains its
  item with `available:false`, `running:false`, state `unknown`, route `unavailable`, a task/id-derived
  name, and a bounded fallback preview. Available running/stopped summaries use route
  `live`/`archive`; unavailable cards do not link. Every collection, including an empty
  `delegated_agents`, serializes as `[]` under R6. The block is composed with one bulk durable
  agent/running/status read so every card has a reload-safe initial value; subsequent `state_update`
  events may update that card from the existing frontend agent store without changing the response
  contract. An older client ignoring the block is unaffected.

  Live refresh reuses the existing vocabulary rather than adding an event: an open run page
  invalidates its own run-detail query on `task_update` (R28) as well as on `pipeline_update` (R17),
  since `task_update`'s bounded payload deliberately carries no creator identity to filter on. That
  keeps R8's publish-after-commit rule and R17's refetch-over-replay boundary intact.

- **R30** — **Run-list pagination and human stage titles extend the existing
  route additively.** Each `GET /api/pipeline-runs` summary adds `current_stage_title`, resolved from
  that run's frozen template snapshot and falling back to `current_stage_id` only when the snapshot
  cannot supply a title; the existing per-run diagnostic states that fallback. The response remains the
  same JSON array, the route keeps its existing `limit`/`offset` parameters, and an additive
  `X-Total-Count` response header reports the number of retained runs from the same read transaction
  as the page. The Runs client requests 50 rows per page and shows **More runs** only while its
  loaded count is below that total. This exposes an exact count/end state without a new route or
  breaking older array consumers. Loaded pages are keyed/deduplicated by `run_id`, remain visible
  during page fetches and live invalidation, and preserve newest-first order.

  The list projection decodes only the run row and frozen template snapshot needed for its summary;
  it does not call full run `Detail` or load attempts/values for every row. `pipeline_update` and SSE
  reconnect invalidate the paginated list as one query family, while `task_update` invalidates open
  run details only and never resets Runs pagination.

- **R31** — **The layout document gains one additive `expanded` list, and
  browser transcript delivery addresses a set of open surfaces instead of one.** `config.Layout` and
  the `/api/layout` request/response shape gain `expanded`, an ordered list of `agent_id` strings
  (FS-02.R49). The response always serializes it as an array (R6); the on-disk document omits it
  when empty, so a `layout.json` written before this change is read unchanged and needs no
  migration. `PUT` validates it exactly as it validates `order` and `density` — no empty id, at most
  four entries (FS-02.R48) — and rejects a violation with the existing structured envelope (R3)
  rather than silently truncating. As with `order`, the server does not check that an id names a
  live agent: pruning an unknown, archived, or out-of-scope id is the client's load-time
  responsibility (FS-02.R49) — and that pruning covers only an unknown or archived agent, never an
  agent belonging to another project, whose id the client reads, leaves unrendered, and writes back
  unchanged. The decoder stays non-strict, so a body omitting `expanded` clears it, which is the
  behavior `groups` already has.

  On the browser side the SSE client's single open-agent id becomes a reference-counted set of open
  agent ids, and registration returns its own teardown so every exit path — collapse, unmount, route
  change, removal tombstone — releases exactly what it took (INV §4). `new_message` appends to each
  registered agent's own transcript slice and continues to update previews for every agent as it
  does today, so a delta for one pane cannot enter another's events. A sequence gap refetches only
  the affected registered agent. The registered set is deliberately not connection-scoped: it
  survives reconnect while `lastPing`, `hydrationIds`, and `lastAgentSeq` continue to reset on every
  `onopen` (INV §1). Each `onopen` therefore fans the authoritative transcript refetch out across
  the registered agents, bounded to four by FS-02.R48 so a reconnect cannot re-create the origin
  connection-pool exhaustion R7 exists to prevent; the fan-out settles every request independently,
  so one failing refetch neither aborts nor silently discards the others (INV §7).

  Fanning those refetches out multiplies an ordering hazard the single-surface client already has and
  FS-03 §6 already records: `setTranscript` replaces an agent's whole event slice, so a response that
  resolves after newer deltas were appended drops them and can revert a resolved permission chip.
  Two rules, both named by that deviation, make recovery ordered (FS-03.R39, INV §1/§5). First, each
  transcript request carries a per-agent monotonic token and a response is applied only if its token
  is still the newest issued for that agent, which is the per-agent request-token pattern INV §1
  already makes canonical and `FilesTab` already uses. Second, applying a transcript
  reconciles rather than replaces: events the store already holds whose `seq` exceeds the response's
  maximum `seq` are retained after it, so a delta that arrived while the request was in flight
  survives. Together these bound the hazard to what it can actually be — the fetched prefix plus any
  strictly newer delivered events — instead of letting a slow response win. No new route, SSE event
  type, or event payload field is added. The raw events needed for that merge are an append-only
  reconciliation tail scoped to the in-flight request, not a permanent second transcript: the
  client creates the tail when fetching starts and drops it when the newest request settles, the
  last surface unregisters, or the agent is removed (INV §1/§4).

- **R32 (planned) — No direct-action HTTP route is approved while the migration is blocked.** The
  rejected loopback proposal would require managed Codex shell networking broader than the action channel. Action
  description is compiled into the packaged CLI and needs no HTTP round trip. If the transport
  selected after FS-17.R20 uses HTTP, this requirement must be replaced by its reviewed bounded
  authenticated POST contract before implementation. Until then `/mcp` remains the shipped
  internal action route and no `/api/agent-actions` compatibility promise exists
  (TS-04.R33–R40, TS-05.R18).


- **R33 — Worktree project surface.** FS-19 adds
  `POST /api/projects/{project}/worktree-fork` (201 on success; Git and validation failures are 422
  with the specific reason; archived sources rejected), on-demand
  `GET /api/projects/{project}/worktree` status, an optional `delete_checkout` boolean on the
  existing project archive and delete requests (honored only for Chuck-owned checkouts, never
  defaulted on — as a body field on `POST .../archive`, whose body remains optional, and as a
  `?delete_checkout=true` query parameter on `DELETE /api/projects/{project}`, which carries no
  body). A consented deletion also echoes the status snapshot as `dirty_known` and `dirty` body
  fields or query parameters so the server can reject a clean-to-dirty change before removal.
  `GET /api/projects` carries per-project `worktree`/`repo_backed` enrichment. A launch, resume, or
  runtime switch whose start had to re-materialize an owned checkout carries a `worktree` notice on
  its session response (FS-19.R7). All use the standard error envelope; shapes and semantics live
  in TS-12 §3.

**R34 — The turn budget extends the existing config route only.** `GET
/api/config` adds optional integer `message_budget_per_turn`; `PUT /api/config` accepts it in the
existing partial-merge body (FS-04.R46). Omission preserves the stored value, and a non-numeric,
zero, or negative submitted value returns the existing field-validation envelope naming the field
and writes nothing, rather than persisting a value that would remove the bound. `GET` returns the
effective value so a client never has to know the default, and the existing corrupt-config fallback
returns the default like every other field. No new route, no new envelope shape.

**R35 — The awaiting-approval attention value ships on the paths that already
carry attention.** The run detail response and the `pipeline_update` SSE event both carry the
derived awaiting-approval state (TS-09.R29) alongside the attention reason they already carry; no
new route, event type, or subscription is added. It is derived on read, so a reconnecting or
reloading client receives the current value from the ordinary detail fetch rather than depending on
having observed the edge (INV §1). The field is non-null in every response and in every test double
(INV §11), and the UI schema accepts it in lockstep with the server shape so a payload the server
sends is never a field the client silently drops (INV §10).

**R36 — Declining and deleting a proposal are two conventional routes on
the existing family, and the list grows a second collection.** `GET /api/pipeline-proposals`
(R16) returns an object with two collections, `pending` and `declined`, each always present and
never `null` even when empty (INV §11), each already bounded by the durable retention limit, and
each entry carrying its proposal id, kind, canonical payload, `created_at`, and — for a declined
entry — `declined_at`. This replaces the pending-only body in the same change as its UI schema and
mocks (R6/R11); there is no compatibility shim, because this API is local and ships in lockstep.
The family gains `POST /api/pipeline-proposals/{id}/decline`, which returns `200` with the updated
record, and `DELETE /api/pipeline-proposals/{id}`, which returns `204`. Both are decided by the
durable conditional claim of TS-02.R29 rather than a read followed by a write, so each answers from
the rows it actually affected: a decline of a record an approval already consumed is `409` with a
typed `consumed` reason, a decline of an already-declined record is `409` with `already_declined`, a
delete of a record that is gone is `404`, and a delete of a still-pending record is `409` with
`not_declined` — Reject first is what makes a removal deliberate (FS-14.R49). An unknown id is `404`
and no route invents a record. Every refusal is a typed R3 error whose reason names the state the
record is actually in, so the surface can explain what happened and refresh rather than retry blind
(FS-14.R57). A decline or a delete that changes a row publishes exactly one
`pipeline_proposal_update` on the existing SSE vocabulary (R17), the same refetch signal an approved
mutation already publishes; neither adds an event type, a payload, or a subscription, and a client
reloads the collections through this route rather than reconstructing them from the event.

- **R40 — One session-scoped file read, returning JSON.** FS-03.R52 adds
  `GET /api/sessions/{id}/file?path=<p>` beside the shipped `.../files`, `.../commands`, and
  `.../file-search` reads (FS-05.R15, FS-03.R30). `path` is interpreted relative to the working
  directory recorded on that agent's session; an absolute path is accepted only when it resolves
  inside that directory, including one that spells the directory in another case when that
  spelling names the same directory on disk (macOS's case-insensitive volumes); only that
  case-variant of the directory is examined, never the requested target. Each refusal is logged
  locally with the requested `path` and its code. The caller supplies a path, never a root. Success is `200` with
  `{agent_id, path, size, mod_time, line_count, content, truncated, language}`, where `path` is the
  relative form the viewer displays, `content` is UTF-8 text, `truncated` marks a bounded partial
  read of a larger file, and `language` is a highlighting hint derived from the file extension —
  never from sniffing content. The response is `application/json` like every other API route: no
  route serves file bytes under a caller-influenced content type, so a browser cannot be induced to
  render a read file as a document. Refusals use R3's envelope with codes that say which boundary
  was hit rather than one flat validation error: `path_refused` (422) for a path outside the working
  directory or inside `.git`, decided on the path's form before any filesystem access or on the
  root's own escape verdict, so the route
  cannot report whether a file exists elsewhere; `not_a_file` (422) for a directory or other
  non-regular file; `not_text` (422) for content that is not valid UTF-8; `file_unreadable` (422)
  for a file the root resolves but cannot open or read, which stays out of the containment
  vocabulary because that file is inside the directory (TS-05.R21, `INV §8`);
  `workspace_unavailable` (422) when the recorded working directory is missing or unreadable;
  `not_found` (404) for an unknown agent and for a file absent inside the directory; and
  `validation` (422) for a missing or malformed `path`. Unlike `file-search`, the read is **not**
  gated on a running record — FS-03.R55 makes an archived session's links work — so it is gated on
  the session row that records the directory, and a non-chat agent is refused as `file-search`
  already refuses one. No route is added for directory listing, writing, or downloading, and the
  existing tracking and search routes are unchanged.

For FS-03.R52 image previews, R40 also returns optional `image: {mime_type, data}` where `data`
is base64 of host-validated PNG/JPEG/WebP/GIF bytes. Images use attachment inspection and its
10 MiB/40 million pixel bounds, are never truncated, and have empty text and zero lines. The
existing safe regular-file open and phone/retained-context authorization apply unchanged. The
response remains JSON; the UI owns and revokes a Blob URL for the loaded snapshot. Text uses
the inclusive suffix limits in FS-03.R144, superseding 512 KiB. Unsupported or corrupt image-extension files return a typed validation error.

**R48 (shipped 2026-09-30) — The existing file read deliberately accepts unrestricted local paths.** This
supersedes R40's working-directory containment when it ships without adding or renaming a route.
`GET /api/sessions/{id}/file?path=<p>` still requires a known chat session, still serves archived
sessions, and still returns R40's JSON shape. A relative path is cleaned and resolved from the
session's recorded working directory, so an unavailable recorded directory still returns
`workspace_unavailable`; an absolute path is cleaned and opened directly and therefore does not
require that directory to exist. The Markdown link classifier converts only local `file:///...`
and `file://localhost/...` URLs to that absolute form; a non-local or malformed file URL is not a
local file-viewer target. Success returns the normalized requested spelling in `path` —
slash-separated workspace-relative for relative input and cleaned absolute for absolute/file-URL
input — rather than resolving symlinks to a different display identity. Rendered-file relative
links resolve from that returned spelling.

The route follows symlinks and admits `.git` exactly like any other path. It classifies the target
before opening so an already-known directory, socket, FIFO, or other non-regular file is never
opened, then verifies the opened descriptor is still regular before reading it. For text, the explicit
`fileReadLimit+1` admission bound, UTF-8 validation, truncation label, metadata source, JSON-only
response, language-by-extension hint, and per-refusal local log stay unchanged (INV §8/§16).
Supported images use R40's validated image payload and attachment bounds instead of the text bound.
`path_refused` is no longer an outside-workspace or `.git` outcome; missing, unreadable,
non-regular, non-text, malformed, and relative-without-workspace cases retain R40's typed errors.
No directory listing, browsing, writing, download, watch, polling, origin proof, or per-read
confirmation is added. File search and tracking keep their existing session-scoped policies.
The loopback route remains behind `localOnly` and explicitly denied by the tailnet route inventory
(TS-05.R24, TS-13.R5, INV §14).

**R49 (shipped 2026-09-30) — The annotation endpoint accepts one additive file-anchor variant.** The
existing `POST /api/sessions/{id}/annotations` request, response, limits, target validation,
append-before-delivery ordering, SSE projection, and error envelope remain R14's single contract.
Each annotation with omitted `anchor_kind` is validated exactly as today: `seq` is positive, and
optional diff location fields require path, side `old`/`new`, and a valid line range. An annotation
with `anchor_kind:"file"` instead requires no `seq`, a non-empty path, no diff side, and either no
line fields or both `start_line >= 1` and `end_line >= start_line`; any other discriminator or mixed
shape is `422 validation`. The TypeScript request/event shape makes `seq` optional only for that
tagged variant and ships in lockstep with Go (INV §11).

The shared annotation formatter gains one branch: a file anchor is rendered as `File <path>` with
its line or line range when present and never as `Transcript event 0`; its legacy transcript/diff
output remains unchanged. The annotation card and pending-tray label consume the same anchor
semantics rather than formatting a second variant independently (INV §2). Paired phones continue
to reach the shared annotation endpoint under TS-13.R16 and may carry the additive variant, but the
handler never reads or validates the named file: it persists and delivers the supplied point-in-time
path/excerpt under FS-13.R12/R25, so this adds no remote file-reading authority.

**R50** — **Agent state exposes optional exact context counts additively.** Every full
`AgentState` projection used by the hydration burst and subsequent `state_update` events carries
`context_used` and `context_size` together when TS-02.R39 has a known pair, and omits both otherwise;
`context_pct` remains required and keeps its shipped meaning. The Go projection, TypeScript
`AgentState`, SSE fixtures, shared-worker retained snapshot, and UI consumers change in lockstep.
No route or event type is added, and older percentage-only producers and clients remain valid
(FS-02.R62, TS-03.R7–R8/R11, INV §10/§11).

**R41 — The steer route preserves one host-owned lifecycle.** When the
adapter returns `promptRequired`, `POST /api/sessions/{id}/steer` submits the unchanged text through
the ordinary prompt path exactly once and returns the existing `202 {accepted, agent_id,
outcome:new_turn}` shape. The route does not retry `startedNewTurn`, because that adapter outcome may
already have consumed the text and started work outside Chuck's turn gate. A runtime that cannot
provide the no-consumption idle fallback is not compatible with the steering lifecycle;
Steer availability remains capability-advertised rather than inferred from the adapter version.

**R43 — Clone has one explicit capability-gated lifecycle endpoint.** `POST
/api/sessions/{agent_id}/clone` accepts no provider/session id and returns `201` with the ordinary
new-session envelope plus `history_handoff:"native_fork"`, `forked_from_agent_id`, and
`forked_from_seq`. The server derives every setting and the native source id from the frozen source
session. It returns `409 agent_busy` for a busy/waiting source, `409 transition_in_progress` for a
competing lifecycle claim, `422 clone_unavailable` with a bounded reason for terminal, missing-native
session or non-advertised fork, `422 fork_support_unknown` when the stored snapshot holds no fork
report (TS-02.R35; the Edit routes return the same code for the same case), and the sanitized
upstream error for fork refusal; none creates a partial target. Agent projections add non-null
`clone:{available:<bool>,reason:<string>}` computed from interface, live state, stored capability and
native-session presence. The server re-negotiates and revalidates before acting, so the projection
is an affordance, not authority (INV §8/§11/§14).

**R44 — Runtime activity uses existing durable delivery plus one ephemeral channel.**
Durable child/task/file-report events remain ordinary sequenced `new_message` SSE events and appear
in transcript reads. Live-only reasoning is a distinct `runtime_activity` SSE payload
`{agent_id,generation,activity_id?,span_id,kind:"reasoning_delta",delta}` with bounded strings and no
transcript `seq`; reconnect discards it instead of manufacturing a gap. `POST
/api/sessions/{agent_id}/background-task-stop` accepts
`{activity_id?:<string>,task_id:<string>}` and returns `202 {accepted:true}` only after the runtime
accepts the targeted stop request; the eventual durable task-state event is the terminal truth.
Unknown/stale tasks return `404`, unsupported runtimes `422 background_task_control_unavailable`,
and peer refusal/transport errors use the standard sanitized envelope. Agent/session collection
payloads expose non-null normalized `runtime_capabilities`; provider extension metadata does not
cross the API. Child tool, result, diff and permission payloads carry Runtime's normalized composite
`tool_call_id`; the existing permission endpoint accepts that opaque value unchanged, so no provider
child-session id or second decision route reaches HTTP.

For the qualified Antigravity route (TS-04.R134), each task lifecycle payload carries its
issuing `generation`. The Stop request includes that generation and the projected
`activity_id` for a child target. The HTTP call remains pending until the admitted provider
acceptance and correlated terminal update arrive. A refusal or expired wait returns a
retryable conflict while the last reported activity remains visible.

**R47 (shipped 2026-09-29) — Backend responses project adapter launch support without extending editable
configuration.** `GET /api/backends` and successful `PUT /api/backends` responses add
`backend_support`, a non-null object keyed by every registered backend type, independently of
configured backend instances. Each value contains explicit `chat` and `terminal` objects with
`available`, `effort` and `fast` booleans (no omitted false values), derived only from TS-01.R36.
Use one projection builder for normal GET, fallback/default GET and successful PUT responses.
Do not add a second endpoint or infer support from credential-check results.

The field belongs to the response wrapper, not `config.BackendsConfig`, a backend/model entry or
session state. Existing request bodies, catalog version, ETag/If-Match semantics, fallback behavior
and validation errors remain unchanged. UI writes use an explicit editable-schema/field projection,
not a spread of the response with selected fields removed; an API
client echoing this response-only field gains no authority and it is ignored rather than persisted
or used for validation. Catalog ETags continue to cover only editable catalog data. A support read
does not execute a provider, refresh its catalog or mutate configuration.

The browser validates editable catalog data normally and parses support metadata separately with
a tolerant per-type/interface boundary, so a bad entry cannot fail the catalog parse or erase good
support for another entry. The parsed field stays outside the editable schema. Missing,
null or malformed support for the selected type/interface means unavailable metadata for the
affected controls under FS-09.R61–R63; it must not invalidate otherwise usable catalog data or fall
back to a provider allowlist. Distinguish missing/unusable metadata from a valid all-false support
value so retry guidance is not shown for known unsupported options. Explicit retry refetches the
existing catalog query without discarding unsaved input. Server and client schema changes ship
together (R11); existing clients may ignore the additive field.

`GET /api/capabilities` remains the host terminal-driver projection. TS-13.R15's phone
runtime-options response and tailnet route permissions remain unchanged: the new desktop field
does not authorize sending backend types, environment, credentials or paths to a phone. Test the
actual JSON response and schema, metadata-free writes/ETags and restricted phone response under
FS-09.A30, not a separately handwritten ideal response alone.

**R51 — Notification navigation is client-only over the existing payload.** FS-02.R64
needs no server, bus, or `notification` SSE payload change: every agent notification already
carries `agent_id` (FS-02.R22). The client keeps `agent_id` on agent toasts (error toasts have
none) and builds the conversation path through one shared helper used by both the toast and the
desktop Web Notification path (INV §2). Navigation goes through the app's existing client router,
not a full page load, so live stores and the SSE connection survive. The desktop path assigns the
non-persistent `Notification`'s `click` handler to focus the window, navigate, and `close()` it
([MDN `Notification: click` event](https://developer.mozilla.org/en-US/docs/Web/API/Notification/click_event));
no service worker or persistent desktop notification is added, so a closed tab's notification
stays inert. A path built from an id is URI-encoded. Mute, dedupe `tag`, toast cap and timers are
unchanged. The phone entry keeps TS-13's Web Push click route. Verify with component tests that
click a rendered toast and its close control, and an `sse.test.ts` case that dispatches `click` on
a stubbed `Notification` and asserts focus, route, and `close()`.

**R52 — Provider runtime metadata is scoped and read-only.** GET/PUT backend responses
add `provider_runtimes`, keyed first by configured backend id and then model id, for Claude, Codex
and Antigravity. Each entry is `{source:"detected"|"ambient"|"backend"|"model",
state:"available"|"missing"|"not_executable"|"invalid", path?, version?, checked_at?, problem?}`. An available
path with no version is unverified, not incompatible. Source identifies which configuration layer
won, and path identifies the launcher. TS-04.R148/R72 own resolution and observation freshness. Empty
maps are `{}`, never null. This field uses the same response-only/tolerant browser parsing and
metadata-free PUT/ETag pattern as R47; malformed metadata cannot erase valid editable catalog data.
The existing global `codex_runtime` field is deprecated and kept conservatively as
`{catalog_status:"unverified"}` for old clients, without a misleading bundled/default path/version.
New UI reads the model-scoped projection only. Unsaved backend/model drafts have no checked
identity; render save-to-check guidance rather than reusing another entry's result or adding a
draft-execution endpoint. `backend_support` retains its independent meaning.
GET performs no version/status command or catalog import for this metadata. The phone projection
and allowlist remain unchanged; no executable paths or this field cross that boundary.

**R53 — Explicit provider refresh is one bounded desktop operation.** Add
`POST /api/backends/{id}/refresh-provider` to R5's Config family, guarded by the existing local-only
chain and excluded from the tailnet allowlist. It accepts only optional `{model_id}` (defaulting
to that backend's default model), with a 4 KiB body limit and the existing catalog `If-Match`
precondition. It cannot supply an arbitrary executable, environment, URL, login command or unsaved
configuration. Validate backend/model/provider before any process work. Unknown targets return 404;
unsupported provider/bad input return 422; stale catalog returns 409 `backend_catalog_changed`.

Run the shared resolution/version/readiness checks and the opted-in, local-only model import.
Return `{runtime:<R52 entry>, credentials:<existing bounded result>,
catalog:{status:"added"|"unchanged"|"disabled"|"unavailable", added_count:<integer>}}` and the
resulting catalog ETag. Missing/unaskable providers and missing/malformed catalogs are truthful
200 result states, not successful readiness claims. Persistence failure uses the standard error
envelope. Under the catalog lock, revalidate the selection/config and original ETag before merging;
if either changed during the checks, return 409 without writing or publishing stale observations.
Keep provider execution outside that lock. Enforce at most two active refreshes process-wide with
no unbounded waiting queue; excess receives 429 `provider_check_busy` with retry guidance.
Invalidate onboarding/catalog queries after a successful check/import as applicable; no prompt or
login is sent. The UI disables duplicate refresh, explains that unsaved Settings changes must be
saved or discarded first, and refetches on completion without overwriting unrelated form input.

**R54 — Backend definitions use installed provider executables.** For FS-09.R102–R104 and
TS-04.R148, accept omitted or explicit `provider_mode: "installed"` from existing catalogs and
requests. Omit the field from writes and responses. A bundled value fails normal validation
before mutation. Retain the existing ETag and atomic-save contract, model and executable overrides,
and best-effort readiness checks after a save. An executable override affects the next start.
The installed Antigravity launch contract retains its effective source and executable identity for
exact Switch restoration.

**R55** — TS-14 §3 owns the closed `/api/think-tanks` REST and `think_tank_update` /
`think_tank_activity` SSE inventory. Versioned bounded pages use standard structured errors,
array collections, stable command receipts and revision checks. Source-file routes resolve opaque
retained source ids through the existing local file reader. Reconnect refills committed room state;
SSE is never canonical history. Archive fetches rooms separately and preserves existing agent
Archive wire shapes. Every room route remains desktop `localOnly`, outside the phone allowlist.

**R56 — Group identity stays in the existing launch and identity contracts.**
Desktop `LaunchParams` admits optional `group`, matching the existing server and phone client.
Launch and identity updates share trimmed-name validation: blank means ungrouped and `_ungrouped`
is reserved, returning `invalid_group_name`; a trimmed label over 256 characters returns the same
code, so the dashboard never receives an unbounded label. No group resource, schema migration or retained empty
record is added. Group edits take the existing per-agent lifecycle exclusion and archive/start
gate before rereading and writing identity, preventing a move during an admitted bulk action;
conflicts use R3's structured error. Persist identity before publishing the existing full
`state_update`; connected desktop/phone entries and reconnect hydration consume that same truth.

**R57 — Project group actions replace global release with scoped lifecycle operations.**
`POST /api/projects/{project}/groups/stop` and `/groups/archive`, each accepting exactly
`{group:string}`. Carry the existing unrestricted trimmed label in JSON rather than imposing
a path-safe name grammar. Resolve a deterministic snapshot of non-archived identities
matching both project and normalized group; an explicitly empty group selects ungrouped members,
while an omitted group is rejected. The reserved `_ungrouped` name remains invalid.
Empty membership returns `group_not_found`.
The project is never archived by these routes. Remove `/api/groups/{group}/release` and its
global-label behavior; migrate all callers to the project-scoped routes without an alias or
compatibility shim. This supersedes R5's release-route inventory and R27's global release
protocol while retaining R27's zero-side-effect lifecycle-conflict guarantee under R58.
Both new routes return `200 {project, group, results:[{agent_id, ok, error?:{code,message}}]}`
after execution, including mixed member outcomes. Preflight failures return R3's envelope;
empty collections serialize as `[]`. A disconnect/cancellation never rolls back already
completed member changes, and retries resolve a new eligible snapshot.

**R58 — Group lifecycle work reuses reservations and member services.** Reserve
the complete snapshot before member side effects: Stop uses TS-01.R16's lifecycle claim and
shared stop/teardown; Archive joins TS-01.R13's agent archive gate and the lifecycle exclusions
needed against Stop/move/start. For Archive, take all agent archive reservations before all
lifecycle claims; never acquire an archive reservation while holding a lifecycle claim. Acquire
each set in stable agent-id order; release
all on preflight conflict with no member changes, and release on every completion/error path.
Reread the snapshot members under reservation to validate project/group/archive state; a
changed member aborts preflight with conflict, and newly joined members are excluded. Do not
take a project-archive claim or call HTTP handlers internally. Factor the existing individual
archive member service for callers that already own its claim, preserving stop/teardown,
durable archive flags, history and SSE publication. Member failure does not archive that member;
if stop succeeded before archive persistence failed, its resulting stopped state remains visible
and its error explicitly says it stopped but could not be archived. Archive flag commits use the
existing transactional `SetAgentsArchived` seam; a failed batch commit archives none of that batch
and reports failure for each otherwise successful member, without restarting stopped agents.
Use at most four concurrent member workers, reuse Stop's existing cap, retain only the admitted
snapshot/results for the request, and honor request cancellation between member operations.
No new group job scheduler or persistence is introduced. Verify conflicts with Resume, Stop,
Archive and regrouping, cross-project isolation, and failures after stop/before archive commit.

**R59 — Persona awareness extends only role configuration.** For FS-04.R56, role
create/read/list/update responses and on-disk Role shape accept optional `chuck_aware`: boolean
false means omit shared awareness prompt additions, true means include them, and absent/null
means true for backward compatibility. Keep explicit false through JSON decoding, validation,
configuration writes and frontend schemas; never coerce it with a truthy fallback. Invalid
non-boolean values use existing field-validation errors. Existing endpoints, ids, permission
tri-state and future-launch-only editing semantics remain. GET role maps continue returning the
underlying definitions; No persona and hidden canonical Default are first-party presentation rules,
not API role aliases or list suppression. The UI editor submits the explicit checkbox value.
Launch/clone/resume/switch request shapes gain no awareness field and offer no per-agent override;
the internal frozen session value is not a new session-setting control or session-summary field.
TS-02.R44 owns the additive transcript metadata and private snapshot representation. Verify the
real role API and frontend decoder round-trip true/false/legacy omission and reject invalid types.

**R62 (implemented 2026-10-13) — Attachment delivery extends existing Send/Steer.** For FS-03.R83:
existing JSON `{text}` requests and response meanings remain compatible. The same prompt/steer
routes additionally accept multipart form data with one bounded JSON `message` part containing
`{request_id,text,files:[{part,name}]}` and matching binary file parts in the declared order.
Reject missing/duplicate/undeclared parts, duplicate identifiers, invalid metadata and changed
payloads under a reused request id. Host-generated descriptors are authoritative; clients cannot
choose filesystem paths, MIME authority or asset ownership. Attachment-only Send is valid;
attachment-bearing Steer is valid only with compatible runtime input capability. Empty JSON Steer
retains its existing consume-held-message meaning. GET held prompt includes optional ordered
attachments and request id; a released held attachment message appears as an optional `recovery`
message, distinct from a live hold. Text-only consumers remain valid. Acceptance responses retain
current delivery/new-turn fields and add request id, normalized attachments and
`attachment_delivery:held|submitted|released|failed|unknown` for attachment requests; retry responses
report current receipt state without pretending that a formerly held message is still queued.
Their `delivery` is `sent` only for a `submitted` receipt and otherwise names the receipt state, so
`unknown`, `released` or `failed` never reads as sent. A refused attachment-bearing Steer (receipt
`failed`) answers with R39's refusal envelope, on first response and on retry, not an acceptance.
JSON prompt/steer additionally accept `{request_id,text,attachment_ids}` for explicit resubmission
of owned recovered copies; client-supplied ids still undergo session ownership, limits and
capability checks. A recovery Send supplies `recovery_request_id` in JSON or the multipart
metadata to name the exact source receipt. The new `request_id` marks the deliberate delivery
intent. Recovery Send and `DELETE /prompt?recovery_request_id=<id>` arbitrate against that receipt
before delivery. A superseded or in-progress action returns `recovery_changed` (409), while a
same-ID Send replays its successor receipt even after the source was settled. Replay also settles
a missed claim finalization once its matching successor is durably retained. A definite refusal
without a successor receipt leaves the source available. A retained released or uncertain
successor can be recovered under its own ID.
The existing parameter-free DELETE behavior is unchanged.
Retries with the same id replay acceptance without provider re-consumption, including after a lost
HTTP response. New field/error schemas move with Go and UI types; arrays normalize to `[]`.

**R63 (implemented 2026-10-13) — Reads and upload bounds are explicit.** New routes are
`GET /api/sessions/{id}/attachments/{attachment_id}` for owned bytes and
`GET /api/sessions/{id}/image?path=...` for explicitly activated local images. Each read resolves
the known chat session first; attachment ids resolve only through that conversation's manifest.
Legacy `/file` remains UTF-8-only. Validate native preview formats PNG/JPEG/WebP/GIF by content;
other formats remain non-preview files. Admission is at most 10 files, 10 MiB each,
25 MiB aggregate raw bytes, 40 megapixels per preview image, and a 26 MiB multipart request bound
(including a 64 KiB message part). Stream each upload to bounded temporary storage; admit at most
one upload per agent and four process-wide. Bound source reads and ACP base64 expansion at the
same ingress, not after allocation; expose typed errors for limit, type, storage and capability
failures. Session responses and the same initial `state_update` agent snapshot expose the shared
additive `attachment_capabilities` projection: `image_input`, `files`, `max_files`,
`max_file_bytes`, `max_total_bytes`, and `max_pixels`. Omit `image_input` when the saved snapshot
has no boolean image advertisement; both desktop and phone allow that unknown state to reach
server wake-time revalidation. Explicit false still disables image Send/Steer and preserves the
draft. Disabled Send/Steer names the reason;
declarations are not a guarantee that a model can interpret every file. Typed upload failures use
`attachment_limit`, `attachment_type`, `attachment_capability`, and `attachment_storage` with their
documented 413, 422, 422, and 500 statuses.
Every refused message parse writes one Warn `message refused` record with agent id, operation
(`prompt`, `steer` or `queue_edit`), parse stage (`content_type`, `metadata`, `file_part`,
`file_bytes`, `trailer`, `json_body`, `stored_attachment`, `message` or `request`), typed code and a
well-formed request id when one was read; text, file names, bytes and parser error text are never
logged (INV §22).
On the qualified Antigravity route (TS-04.R134), include `mime_types` and clamp
`max_file_bytes` to the executing model's advertised allowance. Ordinary uploads
on a legacy Antigravity session use the bounded local reference and ordinary file permissions.
Binary reads set verified Content-Type, `nosniff`, and private no-store caching; files outside
native image types use attachment disposition. Local-image reads occur only after explicit user
activation, never from transcript parsing or scrolling. These routes inherit existing guards.

**R64 — One operator client, existing routes.** For FS-22, extend `internal/cli`
with one injectable HTTP client using existing `dashboardPort` resolution and fixed
`http://127.0.0.1:<port>`. Do not add a remote URL flag, auto-start, user authentication, producer
token, provider side client or generic arbitrary-request command. Reuse the existing operation
methods, paths, JSON/query/header shapes and error envelopes. Path segments and queries are
encoded independently; group labels stay in JSON. Role/project/backend `show` performs an exact
id lookup in the corresponding authoritative collection response; no new item route is required.
New command handlers use shared request/input/output/error helpers, not copies of the current
launch/resume/pipeline HTTP code. Existing entry points may delegate to that client through
compatibility presentation adapters; retain FS-22.R1's legacy default behavior.
Agent status composes existing raw server values as `{session,snapshot,held,permissions}`;
the permissions projection retains raw pending events and an explicit completeness boolean from
the bounded transcript window. A host-origin (peer-Stop) request counts as pending only when it is
the server's `pending_permission` (R71's liveness verdict); withholding another one marks the
projection incomplete. No status read creates a session or a permanent transcript replica.

**R65 — Preserve wire meaning and CLI output.** Implement FS-22.R2's stdout/stderr
and exit contract without changing server error envelopes. Success JSON uses raw JSON values or
number-preserving decoding so unknown fields and integer sequences/ids survive. Human rendering
decodes only its required fields; it never converts a missing state into success/completion.
Parse R3 nested errors and R4 flat/validation errors, preserving safe codes and field-validation
details; absent codes use stable client codes such as `api_error`, `invalid_input`,
`dashboard_unavailable`, `response_too_large`, `invalid_response`, `result_unknown` or `stream_gap`.
Do not print raw HTML, credential values or provider diagnostics as a fallback. JSON stderr uses
one object per diagnostic, also during follow; use an optional `http_status` for HTTP failures.
Treat bulk member failures as nonzero while retaining the authoritative result on stdout.
Binary reads write only to an explicit `--output` destination; stage bounded bytes to an owner-only
temporary file, remove it on failure and publish the destination only after a complete successful
read. Reject destination overwrite absent `--overwrite`; return `{}` in JSON mode after success.
Escape terminal controls in human labels/content; JSON escaping preserves original strings as data.

**R66 — Explicit bounded input and observation.** Read text and JSON files/stdin with
limit+1 readers: 1 MiB per text/JSON input, reduced by any stricter operation bound. Reject
conflicting sources or duplicate flag/JSON fields; preserve explicit false/zero versus omission.
JSON input is one object with no trailing value. Nonstream responses are bounded at 64 MiB,
individual SSE frames at 16 MiB, and live catch-up buffers at both 256 events and 32 MiB.
No implicit fetch-all or permanent retained transcript copy is allowed. A too-large history
response names `--since-seq` as the way to request a smaller suffix; never silently truncate it.
Ordinary requests use a 30-second deadline by default; expose an explicit positive `--timeout`
when a legitimate server operation needs longer, without imposing that total deadline on follow.
Follow uses the existing 10-second pings with a 30-second liveness/recovery window and bounded
backoff beginning at the server's 2-second retry interval. An unrecoverable gap, corrupt response,
missing target or expired recovery budget exits nonzero with the last emitted durable sequence.
At most one stream and one catch-up request are active per invocation, with one bounded tail;
close bodies and cancel outstanding requests on exit, interrupt, overflow or broken output pipe.
Backpressure never starts unbounded writers/reconnects or blocks server publication. A broken
pipe ends observation normally; it never issues Cancel or Stop.

**R67 — Subscribe before reading; recover by transcript sequence.** Follow opens the
existing global `/api/events`, filters by exact `agent_id` and waits for its `hydrated` marker
while buffering that agent's durable `new_message` events. Then read the authoritative transcript
using the user's initial `since_seq` (or the last emitted seq on reconnect). Emit returned events
in sequence, discard buffered duplicates at/below the emitted boundary, and drain the bounded
tail in order before continuing live. Existing keepalive pings also reconcile the durable suffix,
so a dropped final event is recovered even without a later event revealing its sequence gap.
Gaps trigger the same catch-up; overflow drops the observer
connection and refills from durable truth within R66's recovery budget, never silently skipping
events. Reset connection-derived state and discard ephemeral activity on every reconnect.
SSE ids are global bus ids, not transcript cursors; no `Last-Event-ID` replay is assumed.
JSON follow emits the original normalized durable event as each line, including native child
identity; live-only `runtime_activity` emits its original bus envelope, whose type identifies
the different stream shape and whose outer sequence is not a transcript cursor. Follow
uses the seq:0 `session_meta` header only to verify retained history, not as a cursor-bearing
follow event; `transcript --include-meta` can inspect that header explicitly. Empty suffixes
verify history availability through an existing bounded one-event metadata read.
Human output labels reasoning live-only. Unknown normalized transcript events are inspectable; unrelated or
unknown bus event types may be ignored under R8. Initial reads, reconnect races and repeated
events use one reconciliation helper, independently tested against server-origin fixtures.

**R68 — Commands preserve guards and receipts.** FS-22.R8's complete operation
inventory maps directly to the relevant server handlers. Do not widen scope through UI-only or
agent/phone producer routes. `--yes` is a CLI acknowledgement only; forward federation preview
tokens, checkout/dirty/shared-workspace consents, force flags, revisions, ETags and expected limits
through their existing fields. Never fetch a newer revision/ETag and retry a refused mutation
automatically. Preserve full task/room/pipeline input shapes, including effort/fast assignments,
participant mentions and retry targets/attempts. Existing compact stage syntax remains compatible;
`--request-file` JSON supplies fields that compact syntax cannot express and never repurposes
the existing pipeline `--input` flags. Ordinary Cancel requires
`{target:"turn"}`; quota Cancel forwards the exact R60 target/episode/revision. New launch always
POSTs, while legacy launch automatic-resume selection is unchanged. New inspection/settings
commands never create a session or execute a discovered provider command as a side effect.
Do not automatically replay mutations after timeout, connection loss or partial response. Caller
ids for idempotent pipeline/room/attachment requests are generated before submission when absent,
printed on ambiguous failure, and explicitly reusable with identical payloads; they are not new
retry guarantees for ordinary mutations. Help documents read-current-state versus safe identical
retry for each affected operation. Config writes remain field-aware and reject immutable keys;
backend catalog updates require caller-supplied ETag rather than blind replacement.

**R69 — Attachment commands reuse approved admission.** CLI Send/Steer with
`--attach` is implemented only after R62–R63's multipart/receipt/owned-byte seams ship. Reuse one
ordered message declaration with request id and binary parts; stream at most 10 files, each
10 MiB, aggregate 25 MiB, with the existing 64 KiB message/26 MiB multipart limits and native-image
capability rules. Validate bounds while reading even when a source grows after stat. Avoid a
second CLI blob store, private upload route or provider content assembler. Owned-copy resubmission
and recovery dismissal use exactly R62's JSON and query shapes. Save/read commands use R63's
session-owned ids and explicit local-image reader; downloaded bytes have the same file/image
limits, not an unbounded exception to R66. Metadata inspection never triggers a binary read.
No change to server storage, cleanup, redaction, trust or device grants is required by this CLI.

**R70 (implemented 2026-10-13) — Permission modes have a read and a set route.** For FS-03.R88,
`GET /api/sessions/{id}/modes` returns `{current, options:[{id,name,description}]}` from the live
session (TS-04.R92); `options` is always an array, empty when the session advertises none. `POST
/api/sessions/{id}/mode` takes `{mode}` and returns the same shape after the change. The set route
takes the per-agent lifecycle claim (409 `conflict` while one is held) and requires a running chat
agent. A missing `mode` is 422 `validation`; an unoffered mode or a provider refusal is 400
`invalid_field`; no advertisement is 400 `invalid_field`; a provider that reports another mode is
502 `runtime_start_failed`; an agent without a live handle is `agent_not_running`; unknown agents
are 404. Nothing is persisted. Both routes are loopback-only (phone-denied) and reachable from the
CLI as `chuck agent modes` / `chuck agent mode --mode` (FS-22.R8).

**R71 — Host peer-Stop approval reuses the operator permission route.** For
FS-03.R91/TS-04.R94, keep `POST /api/sessions/{id}/permission` and its
`{tool_call_id, decision:"approve"|"deny"}` body. Dispatch host ids through the same runtime
permission authority, never through an MCP input or an ACP permission response. The route
acknowledges the decision, not completion of the stop; the subsequent host audit/tool result is
the execution receipt. Existing duplicate/unknown request status codes remain unchanged. A
historical host id from an ended generation is not pending and cannot become actionable after
restart. Ordinary agent Stop, Cancel, Resume and local API authentication remain unchanged.

Add only TS-02.R49's optional permission origin and peer-notice metadata to current Go/TypeScript
event schemas, live reducers, transcript-window pending projection and replay. Desktop and phone
permission presenters show the bounded server-derived identities, reason and Stop consequences,
with Approve once/Deny for the host origin; ordinary provider permission labels remain unchanged.
Disable repeated submission while a decision is pending and surface failed/expired decisions
without displaying success. The existing operator CLI permission command works with the same
host id. The paired-phone permission route retains its current allowlist/device guard; no new
remote route is introduced. FS-06.A30–A31 cover reload/restart, pending and failed decisions.

**R72 (implemented 2026-10-17) — Quota projections distinguish checking from continuing.** For FS-01.R48–R51 and
FS-04.R59, extend R60's existing `quota` object additively with `next_action:"continue"|"check"`
and integer `checks_remaining` (0..6). Existing continuation-state values remain unchanged:
`scheduled`/`waiting` with `check` display **Will check again at …**; `starting` with `check`
displays **Checking quota…**, while actual original-work admission projects `continue`. An absent
action on old records means `continue`. A check due time never fills `reset_at`, which remains
nullable; clients retain **Reset time unknown**. Reconnect/refetch restores the committed allowance,
phase and due time. Extend closed reason codes with `check_unsupported`, `check_failed`,
`check_timeout`, `check_exhausted`, `check_interrupted`, `check_cleanup_failed` and
`check_ready_but_quota`, each with a bounded human recovery explanation. No probe session id,
provider output, credential or routing data reaches API/SSE clients.

Reuse R60's explicit quota cancellation and live Auto continue save semantics for either pending
action and in-flight checks. Do not hold these requests behind a model check or introduce a probe
endpoint, agent row or chat stream. Publish state-only quota updates; failed probes cannot update
assistant preview/recency, emit ordinary agent-error notifications or append a transcript event.
Update current desktop/phone/CLI decoders and Settings/banner copy together; no new setting or
pairing scope is added. Original-work notices remain the only transcript change and use the new
FS-01.R50 sentence only on corroborated continuation. Verify serialized projections plus rendered
cancel/reload/disable and quiet-failure journeys under FS-01.A33–A34.

**R73 — History health and applied lifecycle state are truthful.** Add bounded
`history_state:ok|degraded` and optional sanitized `history_reason` to the existing conversation/
session projection; absence means legacy unknown, not verified healthy. FS-03.R99's storage latch
blocks new/automatic work without hiding Stop or approvals. A permission request whose record did
not commit is never returned in transcript `events`; while the current generation still awaits it,
the windowed transcript's `pending_permission` may name it, and the full read adds it under
`unretained_permissions`. Resolution or generation exit clears it; it is never persisted, and
it holds at most that generation's pending set. Health errors travel via the existing
non-transcript notification/error surface, avoiding recursive append. Successful canonical recovery
and a durable gap notice permit future work without claiming missing output was recovered.

If a backend-switch marker fails after the target is already active, preserve the actual active
target and return the existing error envelope with an actionable message that the switch applied
but history recording failed; refresh the current-state query before offering another action.
Do not generically report that no switch occurred, automatically repeat it, or restart the native
session solely to repair its marker. Before target activation, normal failure/rollback semantics
remain unchanged. This adds no second mutation endpoint or silent replay policy.

**R74 — Input command and withdrawal responses identify the authoritative operation.**
Desktop/phone annotation requests add stable `command_id`; input Send/Steer reuse `request_id`
for text and attachments. Same ID/hash returns the retained receipt; different payload conflicts
using a structured 409 with no effect. Legacy requests without an ID remain accepted as deliberate
new commands but receive no lost-response replay guarantee; bundled clients always retain IDs for
retryable commands. Native unknown consumption uses typed `delivery_uncertain` (409 when a reply
can still be sent) plus the existing recoverable-input reference, except during automatic
quota recovery under R99. GET recovery survives reload;
CLI uncertainty remains a non-success outcome with no implicit resend.
The uncertainty envelope includes `details.agent_id`, `details.request_id` and the GET prompt
recovery URL. The original receipt remains non-replayable; a deliberate recovered Send uses a new
request ID. Bundled clients supply `held_id` with empty Steer. Its atomic promotion advances
that exact hold's receipt. A changed or consumed expected hold returns `held_changed` (409).

`GET /prompt?recovery_request_id=<id>` adds `recovery_status` for the exact source alongside the
current held and recovery projection. Status is `offered` even when a newer offer masks that
source, `pending` while a Send is in progress, held or awaiting automatic quota recovery,
`settled` after confirmed submission,
dismissal, or durable transfer to a new receipt, and `unavailable` when there is no such recovery.
Known stopped agents return the same projection, with empty held and recovery fields when
neither exists. `input_recovery_changed` carries `agent_id` and `data.request_id` to invalidate both
projections after settlement or release of a claim. Clients also re-read on reconnect and
quota state changes. While FS-01.R42 automation owns uncertain input, exclude it from both
`recovery` and `recoveries` and reject stale resend or dismissal with `409 recovery_changed`.

Held projections include `held_id`. DELETE held accepts optional `held_id` and atomically returns
200 `{withdrawn:true,message:{held_id,text,attachments,request_id?}}` for the exact removed input,
or 200 `{withdrawn:false}` for no hold; an expected-ID mismatch returns 409 `held_changed` without removal.
Bundled clients use the returned content, never cached content. Fields are additive; legacy callers
omitting the expectation can still withdraw the current hold but must use the authoritative reply.
No-hold is idempotent and cannot revive already delivered content.
After durable text-draft restoration, bundled clients acknowledge the exact returned `request_id`
through the existing recovery-dismiss DELETE. They retain recovery if draft persistence fails.
Successful Steer refreshes recovery and fences reads started before that success; only its matching
receipt is cleared locally, preserving unrelated recovery.

**R75 — Annotation assignment can omit source recording.** For FS-13.R35,
the session annotation and validation endpoints accept additive `omit_source_record?: boolean`;
omitted/false preserves R14. On delivery, true is valid only for an `agent` target other than the
source and requires a valid `command_id`; reject a self-targeted opt-out or delivery without that
identity with the existing structured `422 validation` error before effects. Launch preflight
accepts the option before a recipient exists, retaining its existing placeholder target shape and
mail-size/source validation; it cannot deliver anything. Validate the option's boolean type on both.
True skips source transcript reconciliation, append, indexing and source `new_message` publication;
it still validates the source, recipient and batch, uses the same annotation formatter, and commits
mail through the existing receipt transaction before recipient activation (TS-02.R60, INV §15).
No substitute source notice, prompt or nudge is emitted. Normal recipient indicators remain.

Success retains `202 {accepted:true,seq:number,command_id?...}`: `seq` is the actual positive
source event sequence when recorded and `0` when deliberately omitted. Zero is never an event
anchor or proof of failed delivery. Same-command replay returns the same result even when
`source_seq=0`; acceptance must not require a positive sequence. Canonical payload hashing includes
the opt-out only when true, preserving old omitted/false request hashes and receipts; changing the
choice under the same ID conflicts without effects. Existing recorded and ID-less default sends
keep their behavior. The shared UI schema/API client and operator CLI request-file path accept this
additive option and truthful zero sequence together (INV §11). Room endpoints are unchanged.
Verify real serialized omitted/false/true requests and responses, self refusal, source/recipient
validation, transaction failure and lost-response replay, including accepted zero-sequence receipts.

**R76 — retired 2026-10-30:** unshipped session-reset projection withdrawn; FS-01.R57 and
TS-10.R62 use the existing R60/R72 quota projection without additional fields or reason codes.

**R78 — Self-targeted annotations use the message wake, hold and steer seams.** For FS-13.R37,
a `self` target accepts additive `target.steer?: boolean` (omitted when false, so older payload
hashes are unchanged). Before the source event is appended, a non-running source must be a
message-wake candidate (`409` otherwise) and a steer requires a running source (`409`). Delivery
then uses the prompt route's shared recorded assignment-input admission and paused-run continuation
before `SendMessageOrHold` with the annotation block, waking through the shared `wakeAgent`
and retrying once when the session has no handle, or `SteerMessage` for a
steer, mapping refusals as the steer route does. Success adds `delivery`: `sent`, `held`,
`steered`, `new_turn` or `queued` (retained for assignment continuation); same-command replay
of an accepted receipt omits it. All self-targeted input uses a stable annotation-scoped message
receipt through assignment admission, standalone Send and Steer, retaining the ordinary input
recovery states for unacknowledged withdrawal, Stop and uncertain delivery. Restart or interrupted
annotation acceptance cannot enqueue it twice. No new route,
SSE event or held-message shape is added; clients refresh the existing input read after self
acceptance, including replay, to recover held or assignment-queued input.

**R79 — Open an HTML file in the host's default browser only by local explicit action.**
`POST /api/sessions/{id}/file/open-browser` and
`POST /api/think-tanks/{id}/sources/{source_id}/file/open-browser` accept JSON `{path}`.
Resolve through the corresponding existing session/retained-source file-read authority, require
a readable regular `.html`/`.htm` file, and pass its normalized absolute path to the OS without
shell interpolation. The Mac launcher selects the default HTTPS browser rather than an HTML
editor association. Success acknowledges the accepted OS launch, not proof that the page rendered;
validation/read/launch failures return the existing visible error envelope. These routes inherit
the whole-mux local Host/Origin guard and are absent from the remote route allowlist. They add no
raw HTML or linked-resource serving and never run during file reads (FS-03.R109).

**R80 — File freshness extends the existing authorized GETs.** FS-03.R110 uses
`GET /api/sessions/{id}/file?path=<p>&probe=1` and the same query on
`GET /api/think-tanks/{id}/sources/{source_id}/file`. A probe returns bounded JSON
`{path, observed_revision}` without content. The opaque observation fingerprint includes opened
regular-file identity, size and nanosecond modification/change metadata; never use the existing
second-resolution `mod_time` alone. Probe classification/opening uses the shared safe file-read
helpers. Phone probes pass the existing tracked-path filter and no-follow regular-descriptor
checks before filesystem access; no resolved host path is disclosed. Room probes retain the
room's recorded source and Cwd lookup, independent of live session existence. Errors use R3's
existing envelope and read error vocabulary; no listing or filesystem watcher subscription is added.

Ordinary file reads retain the existing response and add `observed_revision`, plus an opaque
`revision` for complete text through 2 MiB and `editable: boolean` with a bounded `edit_refusal` code when false.
Phone returns `editable:false`. Text revision binds resolved target identity, exact full text digest
and access metadata relevant to saving. It is a precondition, never authorization or a path supplied
back as authority. Check metadata before/after reading; an unstable read returns retryable
`409 file_changing` rather than advertising mixed content as a stable revision. Complete text
above 2 MiB is read-only (edit_refusal `too_large` for local editable contexts).
Images and truncated reads never receive a writable revision. Metadata probes
detect observed changes, not every transient write between samples. These additions supersede
R48's no-polling clause only; old clients can keep ordinary GET/Reload.

**R81 — Desktop text saves are explicit conditional file replacements.** Add local-only
`PUT /api/sessions/{id}/file` and
`PUT /api/think-tanks/{id}/sources/{source_id}/file`, accepting JSON
`{path, base_revision, content}`. Session lookup and path resolution match R48; rooms use retained
source membership/Cwd exactly as their GET, including after the source session is removed. Both
PUTs are explicitly remote-denied in the shared route inventory. TS-05.R29 owns write admission.
Reject unknown fields, missing/invalid bounded revision, NUL paths, invalid UTF-8 and content over
2 MiB before mutation. Bound the encoded JSON request to 13 MiB to allow escaped text. A single
shared save helper owns validation, target serialization, version checking and replacement for
both route families. Reject `409 file_conflict` when current exact bytes, identity or relevant
metadata differ from the supplied base; conflict carries no replacement and clients reread via
the same authorized GET for comparison. Refuse missing targets instead of recreating them.

Serialize Chuck saves by canonical parent identity, so case aliases share authority, with
bounded/ref-counted lock entries removed after the last waiter. Under that lock, revalidate the opened parent/target,
hash the complete current text, prepare and sync an exclusively created same-directory temporary
file, preserve supported access metadata, recheck the target revision immediately before atomic
replacement, then sync the directory. Preserve exact submitted UTF-8 bytes and newline spelling.
Clean temporary files on every pre-replacement failure. No shell/tool invocation, in-place
truncate, automatic retry, backup history, unconditional force flag or cooperative external lock
is introduced. Rechecking narrows but cannot close an arbitrary external writer's check/rename
race; this user-approved limitation is explicit, not an atomic compare-and-swap guarantee.

Success is `200` with the saved file snapshot and its revisions, derived from the replacement
that Chuck wrote, not a later unrelated read. A failure after possible replacement returns
`409 file_save_uncertain`; a lost response is likewise uncertain on the client. Keep the draft,
reread and compare, and require explicit action before another save. New edits typed during an
in-flight Save survive its reply; clear only the acknowledged submitted draft generation. Return
`422 file_not_editable` for admission/metadata refusal with a bounded reason; existing not-found,
workspace/unreadable and internal errors retain their meaning. Logs contain path, result and
reason, never file/draft bytes or revision digests. No save event or prompt is sent to an agent.
Verify actual registered HTTP routes, remote denials/filters, adversarial file fixtures, exact
disk bytes/metadata, concurrent saves and failure injection; update UI schemas/client together.

**R82 — Project search is an opt-in view of the existing project archive read.**
For FS-05.R46–R47/R51/R53, extend `GET /api/archive/projects/{project}` with
`view=project_search`; absent `view` retains R20's current archive behavior and response. This view
returns the existing flat project response with `query`, `search_mode`, `total`, `limit`, `offset`
and non-null `results`, including matching non-archived and archived chat sessions. This view
rejects the optional `active` filter rather than turning lifecycle priority into an exclusion.
Scope and the
chat-interface filter apply in SQL before counting/paging. Unknown projects with no recorded
sessions return the existing empty project result; validate project identity through the existing
path boundary. A blank/whitespace query returns no search hits, never an archived-only listing.

Reuse the shared query parser with an explicit project-search mode. Bound this mode to 512 UTF-8
query bytes and 32 terms; quote/escape every literal rather than accepting raw MATCH operators.
For each unquoted term with at least two Unicode code points, append FTS5's `*` outside the quoted
literal; quoted phrases and one-character terms stay exact. Punctuation is tokenized by the
existing `unicode61 remove_diacritics 2` tokenizer (only the final token of a punctuation-bearing
prefix phrase is expanded). Terms remain ANDed within one document. Preserve existing BM25 column
weights and distinct-session collapse. Order in SQL by lifecycle bucket (running non-archived,
stopped non-archived, archived), best-document BM25, `updated_at DESC`, then `agent_id`, before
LIMIT/OFFSET. Default limit is 20, maximum 50; offset remains nonnegative. Invalid view/input uses
R3's 422 validation error. The untagged/unavailable-module path retains metadata-only LIKE semantics,
the same lifecycle buckets and no transcript-location claims. Ordinary Archive queries remain exact.

**R83 — An excerpt reference identifies indexed bytes, not a guessed turn endpoint.**
Project-search rows retain `snippet`/`matched_in` and add optional
`search_ref:{document_id,content_sha256,start_byte,end_byte}` for transcript excerpts, plus
`location_status:"reference"|"metadata_only"|"unavailable"`. Select the best matching transcript
document independently of a metadata document winning overall rank. On that exact FTS row, use
SQLite `highlight()` to identify original-text match intervals: markers must be absent from the
source and are parsed server-side into half-open UTF-8 ranges, never returned as trusted HTML.
Choose the first matched interval in that document deterministically; form a contiguous excerpt
of at most 256 Unicode code points around it, including its beginning and clipping only at
code-point boundaries; a match may be longer than its preview. `search_ref`
names that interval, not the document's last sequence. Metadata-only hits have no reference.
Do not identify an occurrence by searching the clipped `snippet()` string in rendered text.

Close result cursors before dependent lookups on the store's single connection. Enrich one selected
document at a time, admitting at most 4 MiB indexed UTF-8 content per document before allocating
highlight output; larger hits retain a bounded SQLite snippet and `location_status:"unavailable"`.
Enrichment uses a cancellation-aware two-second request budget, at most two in-flight project
searches server-wide and no unbounded request queue. Exhaustion is a visible retryable read error,
not an empty/partial result set. Keep result ordering/counts independent of location availability.

`GET /api/sessions/{id}/search-match?document_id=<d>&sha256=<h>&start=<b>&end=<b>` resolves a
selected reference read-only. Require a known recorded session, a bounded known document id,
64-character hex digest and `0 <= start < end <= content UTF-8 length`; document ids are at most
128 UTF-8 bytes and offsets must fall on valid code-point boundaries. Reject malformed input
with 422 and an unknown session with 404. Verify the current document/digest, source span
boundaries and equality of the retained source slices to their indexed bytes before returning
`{status:"exact",ranges:[{seq,part_index,start_byte,end_byte}]}`; all
collections are non-null. Ranges refer to original projected source parts and may span more than
one event: split intervals across explicitly recorded join separators, omitting those artificial
bytes while retaining every contributing source range. Only unknown/unaccounted-for bytes fail
mapping. Missing/changed content, invalid provenance or unavailable source returns
`{status:"unavailable",reason:<safe bounded explanation>,ranges:[]}`, never a fabricated locator.
Actual storage/read failures use R3 errors rather than becoming a successful unavailable result.
Apply the same 4 MiB indexed-document admission bound before loading/hash verification here.

For rows lacking TS-02.R63 provenance, attempt TS-02.R64's validated transient reconstruction only
on selection/reload, not for every keystroke. All resolver source reads, with or without stored
provenance, admit at most 32 MiB canonical transcript bytes and the existing per-record bound,
one reconstruction per request, two resolutions in flight server-wide, and a two-second
cancellation-aware read budget; stop once all needed source ranges/document boundaries are read.
Budget/source mismatch reports location-unavailable without dropping the hit or modifying data.
The new read inherits the local Host/Origin and session-read boundaries; add no remote allowlist
entry, filesystem path input, repair action, provider call or transcript/query logging.

**R84 — Verify the complete search-to-source boundary.** FS-05.A28–A32 require
real SQLite queries under tagged and untagged builds and real JSON serialization. Prove project
and chat filtering, lifecycle buckets before pagination, prefix/phrase escaping and preserved
ordinary-Archive semantics. Derive expected source event/part offsets from independent fixture
text, including repeated passages, terms across events in one turn, annotations, later assistant
deltas, accents/non-Latin text, empty collections, stale digests and budget exhaustion. Exercise
upgraded old documents and failed reconstruction; verify no GET writes or lifecycle/provider calls.
Keep endpoint/client Go/TypeScript shapes aligned (INV §7/§8/§11/§14/§16/§17).

**R87 (implemented 2026-11-24) — First-run readiness reuses a target-scoped provider operation.** For
FS-04.R62–R64, extend `GET /api/config` with an optional `onboarding.first_chat` boolean derived
from the first-chat seed marker and `onboarding_complete`. When active, the new first-run client
uses the separate provider outcomes below even if the legacy `satisfied` projection is true.
Keep the old response fields for existing clients. An active first-chat config read resolves
catalog and project eligibility without waiting for a provider command; an unchecked backend has
`done:false` with a checking detail until an identity-matching ready observation is available.
Expose the eligible project ids in `onboarding.launchable_projects` for this flow. The server
checks the existing launch path's project and directory conditions before a first chat starts,
including its rule for an owned checkout lost out of band: such a project is eligible when its
recorded branch still exists, and the eligibility check itself recreates nothing (FS-19.R7).
A provider check that is refused, or a save whose check did not finish, logs one bounded record
of backend, model, operation and typed reason (INV §22).

Extend R53's local-only `POST /api/backends/{id}/refresh-provider` with optional
`check_only:true` or an editable `backend` definition. They are mutually exclusive. Check-only
uses the same provider probe against the saved target and imports no models. Existing bodies
without either field retain R53's behavior. Use check-only for independent initial and retry
checks of the seeded Claude and Codex default models. Keep the 4 KiB limit for checks. Cap an
item write at 1 MiB and leave full-catalog editing available for larger definitions. All
variants retain the catalog `If-Match` guard, typed errors and the same result shape. An optional
`bundle_available` boolean in R52's runtime metadata reports whether the provider's packaged
executable resolves. Opening a form performs no check except the first-run readiness flow and
returning from a requested repair. No route or field is exposed through remote allowlists.

For Antigravity, report the installed executable with no bundle alternative. Check-only and item
save check readiness. A request with neither field explicitly imports models from the saved
target's qualified catalog interface (TS-04.R150). It does not enable startup autosync.

**R88 (implemented 2026-11-24) — Save & check writes one backend before probing its committed settings.** For
FS-09.R84 and the explicit first-run bundle choice, reuse R87's backend-definition request with
the same `If-Match` precondition. Under the existing catalog lock merge only that id and validate
the full candidate with the ordinary catalog validator and source-prune/restore path. The target
must already exist and retain its type and default-backend flag. The route does not add, remove,
retype or transfer the default between backends. A failing write starts no probe. Accept only
the existing editable backend fields. Use the committed target's default model and the R53
readiness/import path outside the lock. After execution revalidate the target and catalog before
publishing or importing. A post-commit conflict, busy check or import failure returns an explicit
partial outcome identifying the settings committed and the check/import failure. Use R3 for
pre-commit refusals and include `backend` and optional `check_error` in the success body when a
write committed. Return the relevant ETag and refetch current state on conflict. A stale response
cannot replace an edited draft. R52–R54's original GET, full PUT and refresh contracts remain
available. A check refused before any provider work omits `runtime`/`credentials`/`catalog` from
the partial outcome instead of fabricating results. Go serializers, browser schemas and real API
tests ship together (INV §3/§5/§8/§11/§15).

**R89 (implemented 2026-11-24) — Finish first chat without replaying project creation or launch.** For
FS-04.R64 use the existing project create and session launch services with the explicitly selected
project and backend. Retain each confirmed result in the active setup form. Retry a definite
failure at its failed step. On uncertain create or launch response, refetch current projects or
sessions and offer recovery through the existing lists. Do not automatically replay a request
with an unknown outcome. A confirmed launch exposes its exact chat link even if completion fails.
Complete setup using `PUT /api/config` with `onboarding_complete:true` and optional
`onboarding_backend` and `onboarding_catalog_etag` for the completed launch selection, plus
`onboarding_default_project` naming the launched project. The server applies that candidate
under the config lock only when the stored `default_project` is unset, missing, archived or, during
first-chat setup, not launchable, so a default saved meanwhile survives completion and its retry;
the legacy wizard's resumed completion uses the same field. `Set up later`
sends only the existing completion flag. Only an active fresh setup can promote a default.
Perform the optional catalog promotion under the catalog lock after revalidating its captured
ETag and original default. A catalog changed by another writer or a non-seeded default skips
promotion. A failed promotion or completion write reports the remaining step and retries only
completion. A replay after successful completion has no further catalog effects. Ordinary config
and session calls retain their existing request shapes and behavior.

**R99 (planned) — Extend the prompt resource for chat queue entries.** For FS-03.R132–R135,
`POST /api/sessions/{id}/prompt` keeps the existing Send receipt and `delivery: "held"` outcome.
Replay an accepted request by its original fingerprint before checking capacity. For a valid
request ID, look up the accepted receipt before resolving JSON `attachment_ids` or recording
uploads. When the receipt has TS-02.R73 original-request evidence, compare the action, recovery
source, text and ordered attachment IDs with that evidence. Compute the fingerprint from the
stored descriptors. An exact match replays the acceptance, even when edits or pruning removed the
files. Any difference returns the existing request-ID content conflict, never an invalid upload.
Multipart replay keeps hashing the uploaded bytes. Older receipts keep the current order. Capacity refusal
returns `409 queue_full` before accepting the request, committing uploads or settling a source
recovery. `GET` adds ordered `chat_queue` entries with `held_id`, `request_id`, `revision`,
`after_seq`, text and attachment descriptors. Existing single-hold fields project the current
head, and `queued` retains its assignment meaning. Add a bounded, cursor-paged `recoveries` list
on the same resource. The existing `recovery` field and receipt-specific status and dismissal
continue to work with older clients.

`DELETE` with `held_id` withdraws that entry and returns its saved contents. Updated clients
include the displayed revision. A client that will merge plain text into a local draft adds
`handoff=draft`. The reply then carries `handoff_token` and `handoff_expires_at`, and the receipt
stays `withdrawing` (TS-02.R73). That client acknowledges with `DELETE` carrying
`recovery_request_id` and `handoff_token` only after it durably stores the text. A matching
token returns success, including on retry. A missing, expired or different token returns
`409 handoff_expired`, and the text remains in recovery. `DELETE` with `handoff_token` and
`handoff=release` returns the text to recovery at once. Without `handoff`, or when the message
has attachments, withdrawal releases it to recovery as before. Receipt status reports
`withdrawing` as `pending`, so recovery Send and dismissal without the token refuse it with
`409 recovery_changed`. Empty Steer accepts the same selectors and can claim only the
head. For legacy calls omitting both selectors, keep the single-entry behavior and refuse with
`409 held_changed` when more than one pending entry can be mistaken for the target. An explicit
legacy `held_id` still selects that exact entry. Check the applicable selectors and single-entry
condition in the transaction that claims the head. Reject a stale revision or an entry already
claimed by another action with `409 held_changed`. Dismissing a recovery continues to target its
exact `recovery_request_id`. On a quota-blocked generation, Send requests manual admission of
the head under TS-01.R54. A new message is accepted with `delivery: "held"` even when the head
starts. When manual admission defers to a started continuation, the request stays accepted and
queued. A full queue still refuses Send.

Add an ordinary-turn head admission to `POST /prompt` for **Send now**. The request has empty
text, no attachments, a new `request_id`, `held_id`, `expected_revision` and `admit: "head"`. It
needs no free capacity and no steering capability. The current head and revision are evaluated
under the TS-01.R54 precedence. A free gate admits the head. A gate reserved by this generation's
quota continuation records a pending admission and returns `held`. That includes a reservation
made before `provider_started` commits. Only a turn of any other kind returns `409 turn_active`,
and clients then keep using empty Steer under its capability gate. A non-head or stale revision
returns `409 held_changed` and records nothing. With no live generation, Stop or exit has
already released the queue, so Send now returns `409 held_changed` without waking the agent; an
exact replay still projects its receipt. The admitting transaction writes the TS-02.R73
admission row, so replay by this request ID finds the head receipt and projects its current
state. Send now, ordinary Send and typed Steer share request IDs within a conversation.
An ID already used by another of these commands returns the structured request-content conflict
(409), including when the original Send receipt has moved to an assignment successor. The
successor can already have a Send now admission with that ID. Replaying the admission at the
successor or the original Send at its source still works, and an ordinary Send using that ID
at the successor conflicts. Assignment delivery keeps the moved receipt. Check
both kinds of durable evidence before accepting input or changing the head. An unreadable
identity returns an internal error. A Send now replay projects the current receipt.

Every prompt acceptance reply, including Send now, acknowledges admission and projects the
receipt at reply time under R74. The handler answers once the receipt is `claimed`, and the
turn is then reserved. This is before the marker and before any transport write. In a reply,
`delivery: "sent"` means admitted to a provider turn for delivery. It never means written to the
provider or consumed. `claimed`, `writing` and `submitted` all project as `sent`, and
`attachment_delivery` reports the raw receipt value. A pending manual admission or a waiting
entry projects as `held` with the head's `held_id`. Replay re-projects the current receipt. After
a marker sync failure or a definite transport refusal before the `writing` commit, the release reason
`unsent` returns the existing released envelope. The entry is then offered for an ordinary
recovery without the duplicate warning. `unknown` returns `delivery_uncertain`, including after
a possible partial frame. The exception is uncertain input still owned by automatic quota
continuation (FS-01.R42). Original Send, Send now and replay then return 202 with
`delivery: "quota_pending"` and `attachment_delivery: "unknown"`. Clear the accepted draft
without a resend prompt or a second transcript echo. If automation fails or is unavailable,
the usual uncertainty response applies. `failed` returns its existing envelope.
The first reply's `sent` remained true at the time, since the
message was admitted. History, search and recovery follow the receipt and never contradict a replay
made at the same time. This matches the shipped reply, which answers before the provider call.
Replay of an accepted Send, recovery Send, Steer or Send now never cancels a quota schedule,
whatever delivery it projects. Only the request that admitted the input supersedes automation
(FS-01.R43).
`admit` combined with text, attachments or recovery fields is a validation error. Paired phones
already have this method under TS-13.R5.

`PATCH /api/sessions/{id}/prompt` saves one queued edit. The request carries `held_id`,
`expected_revision`, an edit `request_id`, and the new text and ordered attachment selection.
Support JSON for existing attachment references and multipart for new uploads (R62–R63).
Accept retained references from the addressed revision only. Use the existing validation,
ownership and size checks. Success returns the entry identity and saved revision. An exact
retry of the latest accepted edit replays that result even if the entry left the queue. Reuse
of its edit request ID with a different payload conflicts. An older edit against a superseded
revision reports the stale revision without applying it again. Edit returns no sent-message
sequence. On committed queue or recovery changes, publish the existing
`input_recovery_changed` invalidation for the affected conversation and receipt. GET remains
the authoritative projection across reload and reconnect.

For TS-08.R186, composer Send may mark the request `track_draft_admission` in JSON or multipart
and carry the same request ID in `X-Chuck-Draft-Send-ID`. An exact retry carries both. After
route authorization and conversation scoping, validate the header's request ID before
reading the body. A decoded tracked body must carry the same ID and marker. A mismatch
rejects the attempt without settling either ID. The header lets the authorized POST record
a permanent refusal before body decoding, including the multipart message-part size limit
and the paired-phone JSON body bound. Apply the same receipt rule in the phone guard
when that guard enforces the bound. The limits are 64 KiB for the multipart `message`
part (R63) and 1 MiB for the JSON body.

The server records the admission decision by exact Send ID through TS-02.R73. A permanent
pre-decode refusal with a validated early ID compares and sets terminal refusal against the
same admission decision used by normal Send. If admission already won, preserve its receipt;
if refusal won, no delayed or retried POST with that ID can admit. Proof that a body exceeded
the size bound is a permanent refusal. An interrupted body read, attempt-level upload
contention, failure before identification or failed receipt write supplies no durable refusal.
The guards and parser retain their existing bounds. The existing GET with
`recovery_request_id` exposes an additive `draft_admission` value of `accepted`,
`refused` or `unresolved` for that exact conversation and request. The first two are durable
decisions. Missing evidence returns `unresolved`; a failed read remains an error. The lookup
has no side effects. A later delivery release or uncertain delivery leaves an earlier
`accepted` decision intact and the normal recovery receipt owns the delivered or recoverable
input. The current delivery reply and replay still follow R99. A definite refusal for an
identifiable tracked Send is returned after recording the refusal. Errors that cannot record
the decision are resolved through exact status or an explicit retry of that request.
Transfer tokens, ranges and draft revisions stay in the browser. Clients that omit the marker
keep their existing behavior.

**R100 (implemented) — First-chat Antigravity import uses the saved refresh route.**
For FS-09.R106–R108 reuse R53/R87 without a new wire field. Only for Antigravity,
allow the selected CLI to query its provider for TS-04.R150–R151 choices. Retain the
desktop-only boundary, concurrency limits, catalog precondition and response shape.
Check-only, item save and configuration binding never import Antigravity models.

In FirstChatSetup use the existing check generation and saved catalog snapshot.
Only a current successful check for an explicitly added or selected Antigravity
backend, Check again or its requested repair return can initiate automatic import.
Require available runtime, credentials ok and no check error. Before dispatch require
the same mounted setup visit, selected backend and model, check generation and catalog
ETag, with no pending launch or completed chat. Claim the attempt synchronously per
backend ID for this visit before issuing R87's ordinary import POST with that model
and original If-Match. A model change alone checks readiness only. A deliberate import
also consumes the automatic attempt. Suppress overlapping imports per target and
automatic retries on remount effects, focus, response loss or a refetch. A fresh setup
visit starts empty. No durable attempt marker or background worker.

The import rechecks readiness. Signed-out or unavailable runtime skips discovery.
The first confirmation authorizes one ordinary import even if the second check
returns status unavailable. In that case retain the same listing behavior as manual
import and show unknown status with Try first chat. An initially unknown check alone
cannot trigger import. Never treat a list as sign-in proof. Run discovery outside
the catalog lock. Under that lock re-read
the catalog, require the original ETag, target and executable identity before merge
or publication. Fail closed on read errors and return R53 conflict on replacement.
Use `config.ImportAntigravityModels` once, skipping existing keys and provider aliases.
New entries use the provider ID for name and model, copy the saved source model's
environment and declare no efforts. Validate the candidate before one atomic write
only for additions. Publish the resulting ETag and invalidate existing caches under
R53. Never enable autosync. Return added with actual count, unchanged for a valid
no-op, unavailable for failed discovery and disabled for checks. Preserve R53 write
errors. For unavailable with successful readiness show that the provider returned
no usable list. Keep specific probe failure reasons in bounded diagnostics only.
No changes to Claude or Codex.

Follow TS-08.R165–R166 for setup focus, form lifetime and Settings draft reconciliation.
Track discovery separately from readiness. Preserve current readiness on listing
failure, subject to newer readiness evidence or target invalidation. Refresh the
saved catalog after additions even for a superseded selection. Apply feedback only
to the originating live generation. In first chat, wait for the refreshed catalog
before directing the operator to choose an imported model. If the read fails after
a confirmed save, report the saved count and offer a catalog-only reload. Preserve
readiness for the existing choices and require a successful read before another
import. Never replace a newer catalog or draft from a late response. On conflict
or uncertain commit, require a successful fresh catalog
read before explicit retry, recheck changed targets and never replay automatically.
Disable duplicate submission and same-target launch during the bounded request.
Other providers remain usable. Setup dismissal cancels undispatched work only.

## 3. Interfaces & data shapes

**R61 (planned) — Subscription quota is a scoped observation, not a probe.** FS-09.R80–R81 and
TS-04.R89 add optional `subscription_quota` to the existing live session/agent read and SSE
projections. It contains the source `provider`, `availability:"partial" | "unavailable"`,
fixed `windows:{five_hour:{},weekly:{}}` objects whose individually optional fields are
`used_percent`, UTC `reset_at` and `observed_at`, plus `refresh_available:false` while ACP lacks
a passive read, and an optional declared `reason_code`. Missing fields are unknown, not zero;
the runtime source generation/session is validated server-side, not caller-selected. No account
identifier, credential, raw provider payload, billing data or data from another session is exposed.
Fetching/opening the view reads local normalized observations and makes no provider request;
it does not advance `observed_at`. Omitted or stopped source data maps to unavailable. Preserve
the current authorized session scope on desktop/phone and add no remote account-read permission.
No provider-refresh endpoint or agent tool is added before the passive ACP transport is verified.
Update current Go/TypeScript schemas and consumers together; the operator's API compatibility
waiver applies, with no need for old-client aliases. Verify real serialized partial/unknown shapes,
read failure, source change and stopped-session behavior independently of UI fixtures.
**Superseded 2026-11-12 (planned):** R85 replaces `refresh_available`, the two-value
availability and the single-session source; the rest, including no refresh endpoint, stands.

**R85 (implemented 2026-11-12) — Quota snapshots are a shared backend-scope projection with no refresh
action.** For FS-09.R83 and TS-04.R109, `subscription_quota.availability` becomes
`"complete" | "partial" | "unavailable"` and `refresh_available` is removed.
`reason_code` gains `unsupported_adapter`, `no_subscription`, `read_failed` and `read_timeout`.
Every agent read and SSE projection, running or stopped, desktop or phone, carries the current
observation of that agent's quota scope, resolved server-side from its frozen launch selection;
a change publishes to every agent of the scope. The scope key and routing value are never
serialized. No refresh route, query parameter or agent tool exists, and reading the projection
makes no provider call. The quota-recovery projection of R72 accepts `reset_source:"snapshot"`
(FS-01.R59).

The planned Antigravity projection follows TS-04.R131, including a process-local grouping ID
distinct from the private scope key and a confirmed model-group identifier and label.

**R86 (implemented 2026-11-12) — Clone accepts a Chuck turn boundary.** For FS-01.R58, `POST
/api/sessions/{agent_id}/clone` accepts an optional body `{through_seq, compose_from_seq}`.
`through_seq` is the transcript sequence of a completed root turn's end event in the source;
`compose_from_seq`, valid only with it, names the person's message that began the next turn. The
server resolves the boundary to TS-04.R110's stored fork point and copies the transcript through
`through_seq`; the response adds `compose_text` with that message's text when requested, and
`forked_from_seq` is the boundary. No provider id, message id or fingerprint is accepted or
returned. Refusals extend R43's: `422 clone_unavailable` with reasons `no_fork_point`, `copied_turn` (a turn
end copied into a clone), `other_native_session`, `unverified_adapter`, `not_a_turn_boundary`,
`not_turn_start` (a `compose_from_seq` that is not the message that began the next turn, such as
one sent while the agent was working), and the sanitized upstream
error when the provider or TS-04.R110's replay proof rejects the fork; none leaves partial state.
The transcript read marks each turn-end event with `fork:{available, reason}` computed
server-side from the same checks, so clients never infer eligibility. An empty body is today's
Clone. Update Go and TypeScript shapes together under the operator's compatibility waiver.

**R60 (implemented 2026-10-11) — Quota recovery uses explicit session control and live config.** For
FS-01.R40–R45/FS-04.R53, GET/PUT `/api/config` exposes effective boolean `auto_continue`;
PUT merges an explicit boolean and rejects invalid values under the existing config validation.
Disabling serializes with quota admission: save the disabled policy before cancelling pending
rows; a partial cancellation failure reports the actual saved false state and a readable failure,
while the durable policy already prevents new admission. Re-enable does not revive cancelled
episodes. Config-read failures refuse automatic admission instead of assuming enabled.
Publish committed cancellations to live updates and reconnect snapshots. If projection refresh
fails, report the saved false policy and cancelled state with a save-again recovery instruction;
repeating the disabled save republishes cancelled identities without advancing their revisions.

All ordinary session/agent read and SSE snapshot/update projections carry one optional `quota`
object while the quota episode remains active: `episode_id`, `revision`, `observed_at`, nullable
UTC RFC3339 `reset_at` and `due_at`, `continuation_state` from
`disabled | unknown_reset | scheduled | waiting | starting | cancelled | needs_attention`, and
an optional bounded declared `reason_code`. Optional `progress_confirmed:true` on a starting
continuation hides the banner after the durable notice, including on reconnect. It does not
release the running claim or history gate. Successful continuation clears this active projection;
TS-02.R45 retains the latest durable receipt. A quota object is distinct from context-token usage,
the existing lifecycle state and per-provider subscription-window views. Reconnect and ordinary
refetch restore the same recorded truth. No raw provider payload reaches API/SSE consumers.

Keep POST `/api/sessions/{id}/cancel`, with an explicit body discriminator
`target:"turn" | "quota_continuation"`. Turn cancellation keeps the existing turn-cancel semantics.
Quota cancellation requires the displayed `episode_id` and `revision`, cancels only that pending
intent even when its runtime is stopped, and cannot cancel another executing turn. Return
`{cancelled:boolean}` for the selected target; stale episode/revision returns typed 409 conflict,
unknown identity 404, and malformed/unsupported target 400. Replay against the same already
cancelled episode is a successful no-op. Extend the existing authorized phone Cancel route under
its current session grant; add no remote config/usage permission or scoped-agent policy tool.

The operator waived backwards compatibility for this feature's API. Replace the implicit empty
Cancel body with the explicit target instead of maintaining aliases or transitional handlers.
Update every current UI/CLI/internal client, schema, fixture and operator reference in lockstep;
old client contracts need no compatibility matrix. Existing local/remote guards and error
envelopes remain. Verify serialized Go responses, client decoders, known-stopped quota cancellation,
stale-target races, failed config writes and global disable versus provider admission.

Implementation: `internal/server/config_handlers.go` (`handlePutConfig`),
`internal/server/launch.go` and `internal/server/handlers.go` (read projections),
`internal/server/sessions.go` (targeted cancellation), `internal/server/quota_http_test.go`,
`ui/src/api/client.ts`, `ui/src/api/config.ts`, `ui/src/api/types.ts`,
`ui/src/schemas/config.ts`, and `ui/src/lib/quota.ts`. Supported provider paths currently project unknown reset times; no API claim
of provider-derived timed scheduling is made before FS-01.A28.

Planned additive backend response field (R47; the example shows one entry, but all registered
types are returned):

```json
{"backend_support":{"claude-acp":{"chat":{"available":true,"effort":true,"fast":true},"terminal":{"available":true,"effort":true,"fast":false}}}}
```

Feature-owned request/response fields are specified in the owning FS, including FS-14 for pipeline
templates, run summaries/details, and controls. Cross-cutting shapes:

```json
{"error":{"code":"validation","message":"...","details":{}}}
```

```text
event: state_update
data: {"agent":{...}}

event: hydrated
data: {}
```

Pagination uses `limit` and `offset` where exposed. Query parsing rejects malformed booleans and
integers instead of silently applying defaults.

**R90 (implemented 2026-11-20) — Edit is an idempotent current-conversation operation.** For FS-01.R61,
POST /api/sessions/{agent_id}/edit-last accepts
{request_id, message_seq, expected_revision, text}. It keeps the original message's attachment
descriptors, validating their retained bytes through the normal attachment path, and applies
the existing Send text/body bounds. The authenticated local operator owns this operation;
agent tokens and paired-phone credentials cannot call it. No provider identifiers are accepted.
Validate and reserve through TS-01.R51. Stale message/revision returns 409 edit_conflict;
an honest unavailable state returns 422 edit_unavailable with a bounded reason and next action.
Malformed input uses existing validation errors. These refusals precede acceptance and effects.

Acceptance returns 202 with {agent_id, request_id, phase, revision, delivery, reason?}, identifying
the accepted operation rather than completed model work. GET
/api/sessions/{agent_id}/edit-last/{request_id} returns the same receipt-backed result and the
recoverable replacement input for its local operator. Repeating the same request id and exact
payload returns that operation; another payload under it returns 409 request_conflict.
After acceptance, failures update the operation result, including whether the original or
revised conversation is active, and never masquerade as a side-effect-free refusal.
Existing Stop and turn Cancel target the edit transition under TS-01.R51. Recovery follows
TS-02.R69's edit-aware receipt handoff; a precommit aborted edit cannot become an appended
ordinary Send, and postcommit recovery cannot apply a second revision. The agent snapshot's
edit_recovery {request_id, message_seq, text, reason?} names the newest aborted edit not yet
acknowledged, so a client without the request id finds it after reload. POST
.../edit-last/{request_id}/acknowledge (204, 404 for no such aborted edit) ends the offer
only when a later Edit of the text is accepted or the person discards it; opening, cancelling
or reloading keeps it. Reopening the editor revalidates the message like any new Edit.

**R91 (implemented 2026-11-20) — Message actions and revision reads share server-owned eligibility.** For
FS-01.R60–R62, transcript responses carry an active history_revision (zero for legacy history).
Eligibility inputs are server-computed and live: each root turn_end carries R86's `fork`
marker, and agent snapshots carry `edit: {available, reason?}` (the agent-level gate) and
`runtime_capabilities.complete_turn_fork`. Clients only locate the turn: a fork target is the
completed root turn containing the message, including its final sent message, and an unfinished
turn has an unavailable reason. Edit appears only on the latest person's message; a later
message also needs the previous turn's `fork` marker and the complete-turn capability. The
edit route re-applies TS-01.R51 and TS-04.R113 checks rather than trusting client inference.
*As built 2026-11-20:* this replaces the planned per-message `message_actions` field, which
could not stay current on live events without republishing earlier messages.
The clone route's existing through_seq behavior remains R86. Legacy compose_from_seq remains
compatible as the old clone-and-compose API; the new UI never routes current-conversation Edit
through it.
*As built 2026-12-09 (FS-01.R63/R64, TS-04.R126–R128):* each root turn_end also carries
`point: {fork, rewind}`, each `{available, reason?}`, for the provider point before that turn,
and agent snapshots carry `runtime_capabilities.session_rewind`. A later message's Edit reads
its own turn's `point.rewind` instead of the previous turn's `fork` marker and the complete-turn
capability. Fork from here on the latest completed turn needs only the clone affordance; an
earlier turn reads the next turn's `point.fork`, then its own `fork` marker. through_seq follows
the same order, and its refusals add the not-recorded and no-reply-identity reasons. The edit
phase may be `rewinding`; while it is, Clone, switch runtime and input refuse with the
editing-in-progress reason, and the clone affordance carries it.
*As built 2026-12-10 (NATIVE-REWIND-4):* each root turn_end also carries `fork_target: {plain,
cursor}`, each `{available, reason?}`, computed by the same function clone admission applies.
`plain` needs a completed turn; `cursor` also needs the turn's recorded reply fingerprint.
Fork from here reads the turn's `fork_target` first, then the order above: the latest turn needs
`plain`, and the next turn's `point.fork` route needs `cursor`.

Agent/session snapshots carry the current history_revision and any nonterminal edit's
request id, phase and bounded reason. A committed conversation_revision event invalidates
transcript, preview, usage, search and action projections before replacement input events.
Desktop, phone, operator transcript reads/follow and reconnect hydration replace their active
view from the committed revision; a cursor alone must not retain a superseded reply.
Operator follow treats a folded page's superseded range as continuous; when a revision reaches
already-emitted output it emits that revision record first as the reset boundary, then the
refreshed active view, so earlier sequences repeat only after the boundary.
Readers unable to consume the revision event fail visibly and refetch rather than silently
dropping it. Keep raw audit bytes in retained storage and explicit immutable references under
TS-02.R70. No revision event exposes native session ids or replays control effects. Update
Go/TypeScript payloads, clients and the event registry together (INV §1/§10/§11/§15/§19).

**R92 — Desktop browser failures reach the dashboard log.** `POST /api/diagnostics/browser`
takes `{reason, route_kind, mount_state, visit_id}`, plus typed detail for the attachment
reasons, and answers 204, writing one Warn record to the TS-01.R15 log. Every field is allowlisted:
reason is `error`, `unhandled_rejection`, `render_error`, `shell_missing`, `attachment_refused` or
`send_failed`. `attachment_refused` requires `failure` `directory` or `unreadable` and nothing else;
`send_failed` requires `failure` `attachment_unreadable` or `transport` and `operation` `prompt`,
`steer` or `queue_edit`, and may carry the message's well-formed `request_id`; other reasons carry
no detail; route kind is the first path segment's page kind (`dashboard`,
`project`, `agent`, `think_tank`, `archive`, `pipelines`, `tasks`, `settings`, else `other`);
mount state is `mounted` or `missing`; visit id is a per-page-load random token. Anything else is
400 and unlogged; unknown fields are ignored. The server writes at most 30 records a minute. The
desktop bootstrap reports uncaught errors and rejections, route error-boundary catches, and a
foreground return that finds a previously mounted application shell gone, once per reason and route
kind per visit; a healthy return sends nothing. It reports a refused drop once per failure, and a
message request that ends without an HTTP answer once per request, naming whether an attached
file's bytes could not be read or the transport failed; at most 50 reports leave one visit. Console text, paths, stacks and page content never
leave the browser. The route is desktop-only and denied to the phone (TS-13). The page cannot
attest to what Chrome painted (INV §22).

**R93 — Project resources have dedicated local read routes.** For FS-11.R11–R16,
`GET /api/projects/{id}/resource-files` returns an on-demand metadata catalog with an optional
root-relative `folder` scope. Its `entries` array carries `path`, `name`, `kind` (`file`,
`directory`, `symlink`, or `special`), and `mod_time` (UTC RFC 3339 or null if unavailable).
Paths are root-relative with `/` separators and preserve the original spelling. The catalog also
carries `project_id` and the requested `folder`. Return an explicit `partial` flag and
`partial_reason` (`unreadable` for skipped entries, `limit` for a reached limit, which wins). A missing legacy resource root returns a complete empty
catalog for the default scope. An invalid project, unusable root, or missing selected folder uses
the existing typed errors; a selected folder that exists but cannot be opened is
`file_unreadable`, distinct from `not_a_file` for a file or link. The request changes no filesystem
state. Sort file rows by the filesystem's full-precision modification time descending (the wire
`mod_time` preserves nanoseconds with nine fractional digits), then name and path ascending. Provide a null-safe client schema and use
`Cache-Control: no-store` for catalog and content responses.

Bound one catalog request to 20,000 visited entries, 8 MiB encoded response, 64 directory levels
and five seconds of traversal. Apply limits while walking and collecting, release opened
descriptors on exit, and stop taking work after cancellation. Admit at most four concurrent
catalog scans per process with no server-side queue. Report admission refusal as retryable 429 `resource_scan_busy`. An
incomplete scan is identified as such even when its returned entries are empty. Allow a new scan
scoped to a known subfolder after a broad scan hits a limit. Catalog construction reads metadata
only and retains no server cache or index. No scanning on dashboard hydration or agent activity.

`GET /api/projects/{id}/resource-file?path=…` loads one root-relative file through TS-05.R30 and
the existing bounded UTF-8/image snapshot logic, using a project-qualified response identity
(`project_id`) and no editable revision (`edit_refusal: project_read_only`). Serve JSON only. Reuse the existing read-limit, truncation, and format
refusals. Browser loader schemas and server responses ship together. No project edit, native
HTML launch, CLI, MCP, SSE, or paired-phone equivalent is introduced (INV §2/§7/§10/§11/§14/§16).

**R94 — Reveal a validated file in Finder via a local POST.** For FS-03.R119 and
FS-11.R16, add `POST /api/projects/{id}/resource-file/reveal-in-finder` and
`POST /api/sessions/{id}/file/reveal-in-finder`. Both take a bounded JSON `{path}` and return 204
when the macOS reveal command accepts the request. Use the originating read authority in
TS-05.R30/R31. Surface unknown, invalid, unreadable, unsupported, or failed actions through the
existing typed envelope; an unsupported host returns `not_implemented`. Expose host support as
`reveal_in_finder` in `GET /api/capabilities` so only supported desktop clients present the action. Existing HTML **Open in browser** behavior in
chat is preserved. Both routes are explicitly denied by the remote route inventory.

**R95 — Project eligible suggestions for agent chat composers.** Add opt-in
`?purpose=composer` to R24's existing `available-commands` GET for FS-03.R122. Use the live
snapshot's owning adapter type as captured at launch, including custom backend IDs. For
`codex-acp`, include only items with a leading `$` and a nonempty name after it. A snapshot
without such items returns an empty `commands` array. For `claude-acp`, use the full snapshot.
Reuse the same snapshot read and command item fields. The opt-in response adds `inline_names: true`
for these two adapters only. Other adapters get the full snapshot with that field omitted. The
unqualified GET keeps its existing response. Both listeners apply the same projection and typed
errors. Cover empty and mixed snapshots, custom backend IDs and the unqualified GET through the HTTP boundary
(TS-13.R32, INV §2/§11/§14/§17).

**R96 (implemented 2026-12-01) — File search adds the project's shared files.** For FS-03.R123, R24's
`file-search` response adds `shared_files: [{path, rel}]`, where `path` is the absolute file path
and `rel` the slash-separated path under the agent's project resource root (FS-11.R1). Resolve
the root only from the agent's recorded project id through R93's `openProjectResourceRoot`, and
walk it with R93's descriptor-relative, no-follow scan. Keep `file` entries only. Rank `rel` with
R24's scorer. Break ties by full-precision modification time descending, then `rel`. Cap the list
at 50. An empty query orders by time alone. Admit the walk through R93's shared scan slots without
waiting; a busy slot, missing root, unusable root, timeout or other failure yields an empty array
and never changes the response status. Bound the walk to one second and R93's entry limits, and
return its partial results. Omit a shared entry whose canonical path is inside the canonical
working directory. The walk reads metadata only, retains no cache or index, and logs no names.
Keep `files` and every existing error unchanged; the remote listener keeps refusing the route.
Update the client schema in the same change, defaulting a missing field to an empty array. Cover
ordering, ties, the cap, hidden files, symlink and special-entry exclusion, another project's
root, a busy slot, a missing root and the nested-root case through the HTTP boundary
(TS-05.R30, INV §2/§7/§11/§14/§16/§17).

**R97 (implemented 2026-12-02) — Question events, projection and answer route.** For FS-03.R124–R129 and
FS-22.R14, transcript events add:
- `question_request {question_id, tool_call_id?, message, fields[], expires_at}`. Each field is
  `{key, kind: text|single|multi|number|integer|boolean, title?, description?, required,
  default?, options?: [{value, title, description?}], format?, min_length?, max_length?, minimum?,
  maximum?, min_items?, max_items?, secret}`.
  The runtime discards supplied secret defaults before creating the request. Secret fields omit
  `default` in the event and pending projection.
- `question_resolved {question_id, outcome: answered|skipped|timed_out|cancelled|withdrawn,
  answers?}`. A secret answer is recorded as `{"hidden": true}`.

An unrenderable question emits the existing `notice` with severity `info`, the title **Question
not shown** and the body *This agent asked for input Chuck cannot display.* The transcript window
and full read add a server-derived `pending_questions[]` (the `question_request` shapes), using
the same runtime liveness verdict as `pending_permission`. A historical request without a live
question folds as **Cancelled**.

`POST /api/sessions/{id}/question` takes `{question_id, action: "answer"|"skip", answers?}` and
caps the body at 256 KiB. It returns `200 {question_id, outcome}` on success. Errors:
- `400`: malformed JSON.
- `404`: unknown agent.
- `409`: the question is not pending, including after timeout or withdrawal.
- `422 invalid_answer {field}`: an action other than answer or skip, an unknown key, a missing
  required field or a value outside its constraints.

The server validator is authoritative, and the UI mirrors it. A `question_request` that fails to
commit is declined at once (TS-04.R118) and never projected. The event bus publishes
`question_required` with agent id, title and the opaque question id. It stands in for that transition's
`waiting_input` notification and merges with it in the bus and `uiStore`, as `permission_required`
does, under the `permission_required` mute key.
Update the Go and TypeScript schemas and reducers in the same change.

For TS-04.R146–R147, async requests add `delivery:"async"` and have no `expires_at`.
Live actions expose `answer_mode:"steer"|"follow_up"` when the mode is available
and `claimed:true` while an answer is being settled. An async answer must echo its
mode. A `409` can include the current `answer_mode` or a terminal `outcome`.
Resolutions can also report `superseded` or `delivery_unknown`, and can name their
input receipt with `request_id`. Agent status can report `question_dispatch` as
`sending` or `recovery_required` from the receipt, independently of turn status.
`GET /api/sessions/{id}/question` returns `{pending_questions}`. An exact
`question_id` query returns `{question, resolution?}`, or `404` if the question
is absent. The agent-scoped `question_actions` stream event asks clients to
refresh action availability. It carries no form or answer content.

The operator CLI adds three commands:
- `chuck agent questions <id>` lists `pending_questions`.
- `chuck agent answer <id> --question-id Q` takes answers as `--answers-file FILE|-` (one
  `{key: value}` object) or repeated `--field key=value`, typed from the pending field. A
  multiple-choice key repeats once per option. `--field` is refused for a secret key, so a secret
  comes only through `--answers-file` from a file or `-`. For async questions
  the command defaults to `steer`. `--start-follow-up` explicitly allows idle work.
  (`--json` stays the shared output flag.)
- `chuck agent skip-question <id> --question-id Q` skips.

The commands exit nonzero on `409` or `422` and name the field. Verify route status codes, races
through the HTTP boundary, projection after reload and restart, redaction and CLI fixtures
(FS-03.A98–A100, FS-22.A11; INV §5/§8/§11/§14/§16/§22).

**R98 — Atomic group rename.** For FS-02.R87, `POST /api/projects/{project}/groups/rename`
accepts exactly one JSON object `{group:string, to:string}` of at most 16 KiB; unknown fields or
any value after it is `validation`. Both are normalized like R57; `group` must be named
(blank is `validation`), and a blank `to` or a `to` equal to `group` is `validation`. Resolve the
non-archived members of project and group in stable id order; none is `group_not_found`. Take
each member's lifecycle claim and start gate as the identity route does (R56), reread under them
and abort with `conflict` on any contention or changed member, changing nothing. Write the new
label to every member in one store transaction that first rereads the project's non-archived
members of `group`; if they differ from the selected set (a concurrent rename or a member joining
or leaving), return `conflict` and change none. A failed commit changes none. Then publish each
member's `state_update`. Returns `200 {project, group, to, agent_ids}`. Phone access is denied.
Retained collapse preferences are not migrated. A label in the project's saved group order (R102) is
replaced in place for a fresh destination, or removed when `to` already has active project members,
including a destination absent from the saved list. A stale saved destination with no active
members is removed first; a fresh rename keeps the source's place, or remains unplaced when
the source was unplaced. Membership and order use a durable staged
order with a token committed in the membership transaction. A staging write failure aborts
membership; after commit, readers recover the staged order even if finalizing the project file
fails. Ordinary project edits retain or resolve that recovery state.

**R102 — Group order.** For FS-02.R94, every project response carries `group_order`, a list of group
labels, empty when alphabetical. `PUT /api/projects/{project}/groups/order` accepts exactly one JSON
object `{groups:[string]}` of at most 256 KiB, with labels normalized like R57; a blank or repeated label
is `validation`. It replaces only that field under the project read-modify-write lock, republishes one
active member's state so connected phones reread projects, and returns `200 {project, group_order}`.
An unknown project is `not_found` and an archived one `conflict`. Ordinary project writes ignore the
field and keep the stored value. Phone access is denied.

**R101 — Agent card facts.** `state_update` adds `state_since` (epoch milliseconds), `new_reply_at`
(present only while the newest completed reply is unopened) and `task` (`{name, state, waiting_on}`:
the agent's open assigned task, otherwise its latest; `waiting_on` counts unfinished watched tasks and
is present only while waiting). Each is omitted when unknown. A task update republishes its agent's state,
except running confirmation, which can hold the turn lock and follows the turn's own status write.
`message_recency` and live `new_message` envelopes may carry `last_user_message`: the person's
newest accepted text, whitespace collapsed and at most 240 characters. `POST
/api/sessions/{id}/opened` with `{replied_at}` records that the reply with that time was on screen
(FS-02.R92) and returns `204`; a time that is not a positive integer is `validation` and an unknown
agent is `not_found`. A held question's status detail is `Question: ` and its bounded text.

## 4. Invariants

- **INV §1:** reconnect/hydration resets connection-scoped derived state.
- **INV §8:** snapshot + subscribe is atomic; publish follows the authoritative write.
- **INV §9:** cancellation and shutdown primitives reach long-lived HTTP handlers.
- **INV §14:** Host/Origin validation wraps the entire mux, including raw `/mcp` and WebSocket paths.
- **R11 — UI/API lockstep.** A payload field changed in the server is changed in `ui/src/api` schemas
  and tests in the same completed change; permissive client parsing is not a substitute for a specification update.
- **R13 — Config map normalization.** A config response with a map that the UI iterates, including
  `backends` and each backend's `models`, must never expose a nil map as JSON `null`. A malformed or
  structurally incomplete hand-edited document follows its feature-owned fallback/error path with a
  diagnostic that names the source file; the UI still uses a null-safe boundary guard.
- **INV §10:** the Settings surface, HTTP responses, client schema, and lifecycle composition ship
  together; no API field or directory is left unreachable or undocumented.

## 5. Deviations & open decisions

- **History health projection shipped 2026-10-20 (ASW-1, R73):** `history_state`/`history_reason` are on the agent state
  projection (`state_update`, list and detail). The storage latch is a 409 `conflict` whose message
  explains that nothing was sent and the draft is kept; no UI banner reads `history_state` yet.

- R62–R63 were approved 2026-10-12 and implemented 2026-10-13. Verification covers loopback and
  authenticated TLS route journeys, malformed/oversized upload rejection, recovery/dismissal and
  session/SSE capability projection equality. Multipart extends the same Send/Steer intent rather
  than introducing a competing delivery action; existing text-only request/response contracts
  remain compatible.

- R56–R58 shipped 2026-10-10. The user waived legacy release compatibility:
  that route is removed and replaced by project-scoped actions. TS-13.R24 defines the
  confirmed paired-phone group access extension; no database migration or retention change.

- **Pipeline replacement:** TS-09.R44 changes pipeline template/start/detail payloads to version 2
  without retaining old pipeline payload compatibility, under FS-14.R69. Existing route families,
  envelope, revision/refetch and proposal-confirmation contracts remain; add
  `POST /api/pipeline-runs/{id}/replace-orchestrator` with expected run revision, request id and
  optional bounded recovery input. Task state/control additions follow TS-10.R34; stage task
  mutations return `pipeline_control_required` and name the run action. R16/R29's old attempt and
  one-hop projection shapes are superseded when this replacement ships. The delegated items in
  `stage_tasks[].work` carry an optional `agent_name` from the same agent snapshot as their route.
  The client refreshes the name from the agent store when available (FS-14.R39).

- Error envelopes remain mixed as described by R3–R4. Standardization is a compatibility change,
  not cleanup that may be done opportunistically.
- JSON handlers do not yet apply a shared maximum request-body size. Field-level limits protect
  several operations, but uniform pre-decode bounding is a security/API backlog item.

## 6. Traceability

- First-chat Antigravity import (R100): `ui/src/features/onboarding/FirstChatSetup.tsx`
  and `internal/server/provider_refresh.go`. The setup component and saved-route fixture tests
  cover the separate sign-in check, import scope and refusal of stale results.
- Operator wire contract (R64–R69): `internal/cli/operator_client.go`, `operator_output.go`,
  `operator_follow.go`, `operator_attachments.go`, agent/status/management/workflow command
  files and `pipeline.go`; independent wire, input/error, SSE race and built-binary process
  evidence lives in the corresponding `operator_*_test.go` files.
- Planned backend support (R47): `internal/server/{handlers,config_handlers}.go`,
  `ui/src/schemas/backends.ts`, `ui/src/features/{launch,settings}/` and
  `ui/src/components/grid/CardContextMenu.tsx`; FS-09.A30–A32 cover
  response serialization, browser consumption, editable-data separation and recovery.

- Route inventory: `internal/server/routes.go`.
- **Steer lifecycle (R39/R41):** `internal/server/sessions.go`
  preserves the existing steer response shape while routing `promptRequired` through the ordinary
  prompt seam; `internal/server/queue_steer_test.go` covers the public `new_turn` outcome.
- **Empty Steer selectors (R99):** `TestSteerRouteRejectsStaleHoldRevision` and
  `TestSteerRoutePromotesOnlyExpectedHold` check the HTTP refusal, retained queue and provider
  wire. `TestSteerRoutePromotesTheHeldMessage` covers a selectorless request with one entry.
  `TestPromotionSubmissionLosesHeadToAutomaticAdmission` checks the stale reply and winning
  Send receipt when automatic admission wins on either side of the promotion's receipt read.
  `TestSteerRouteConflictsWhereThereIsNothingToSteer` covers capability refusal with the
  original Send still held.
- **Send now request IDs (R74/R99):** `TestSendNowIDConflictsWithSendAndTypedSteer`
  and `TestMovedInputReplayDoesNotSendAnotherProviderTurn` exercise the structured conflict
  in both directions at the prompt and Steer routes. Send now submission tests cover the
  claim after a competing receipt write, unavailable evidence and replay after Stop.
  `TestMovedInputCannotReplayOverSuccessorsSendNow` verifies both original replays and the
  conflicting successor Send after an assignment receipt moves.
- Errors/middleware: `internal/server/apierror.go`, `middleware.go`, `security.go`.
- SSE/bus: `internal/server/sse.go`, `internal/bus/bus.go`, `ui/src/api/sse.ts`.
- Terminal upgrade: `internal/server/terminal.go`.
- Archive action and grouped query routes: `internal/server/{archive,archive_actions}.go`,
  `ui/src/api/client.ts`; `TestArchiveProjectRespondsWithActionLists`.
- Composer autocomplete (R24): routes in `internal/server/routes.go`, handlers beside
  `internal/server/files_commands.go`, runtime command snapshots from TS-04.R24, and client shapes in
  `ui/src/api/{client,types}.ts`.
- Directory picker (R26): `internal/server/directory_picker.go` (claim, osascript runner, output
  verification), the client function in `ui/src/api/config.ts`, and
  `internal/server/directory_picker_test.go` (`TestDirectoryPickerReturnsSelectedDirectory`,
  `TestDirectoryPickerCancelIsEmptyNoContent`, `TestDirectoryPickerFailuresAreSafeAndOpaque`,
  `TestDirectoryPickerIsSingleFlight`,
  `TestDirectoryPickerRequestCancellationClosesPanelAndClaim`, `TestVerifyPickedDirectory`,
  `TestIsPickerCancel`, `TestPickDirectoryViaOSAScriptHonorsCancelledContext`).
- Appearance config projection: `internal/server/config_handlers.go`,
  `internal/server/config_endpoint_test.go`, `ui/src/{api/config.ts,schemas/config.ts}`.
- Regression anchors: `TestUnknownAPIPath404`, `TestStartShutsDownWithOpenSSEClient`,
  `TestDNSRebindingHostRejected`, `TestCrossOriginRequestRejected`, SSE reconnect tests in
  `ui/src/api/sse.test.ts`.
