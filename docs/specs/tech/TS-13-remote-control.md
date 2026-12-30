# TS-13 — Remote control

**Status:** Partial
**Code:** `internal/remote/`, `internal/server/remote*.go`, `ui/remote.html`, `ui/src/remote/`
**Absorbed:** —

## 1. Scope

The architecture behind FS-20: Chuck's embedded Tailscale node, the second (tailnet) HTTP
listener and its guard, phone pairing and device credentials, the phone's API allowlist, Web Push
delivery, keep-awake, and the phone web-app bundle. Out of scope: any Chuck-operated relay,
cloud service, or account; Tailscale Funnel or any public exposure; native phone apps; changes to
the loopback desktop interface's trust model (TS-05.R1–R3 keep governing it).

Verified evidence (2026-09-25, `tailscale.com` v1.102.5 source): `tsnet.Server.ListenTLS` fetches
certificates on handshake through `LocalClient().GetCertificate` and refuses to start unless the
tailnet has MagicDNS and HTTPS certificates enabled (`tsnet/tsnet.go:1371-1394`);
`local.Client.WhoIs` returns `Node.StableID` and `UserProfile.LoginName` for a peer address;
`ipnstate.Status.CertDomains` names the node's certificate domain; the interactive sign-in URL is
readable as `StatusWithoutPeers().AuthURL` with `BackendState`; `Server.Close` is idempotent and
closes listeners before shutdown. The module requires Go ≥ 1.26.6 and adds roughly 15 MiB
(stripped) to 22 MiB (unstripped) to a binary. Apple documents Home Screen web apps as having
cookies and storage separate from Safari (WWDC23 session 10120), so pairing must complete inside
the installed app on iOS.

## 2. Design & constraints

- **R1 — One process, one remote subsystem.** `internal/remote` owns the tailnet node,
  pairing, device credentials, push delivery, and keep-awake. The existing server process hosts it;
  no helper process, daemon, or second binary is added. A remote-subsystem failure never stops the
  loopback server, agents, tasks, or pipelines; it surfaces only as FS-20.R2's **Unavailable** state
  with a stable reason code. Rationale: remote control is an optional channel, not a runtime.
- **R2 — The tailnet node is an embedded `tsnet.Server`.** Hostname is the product name
  (FS-00.R19), state lives in `$CHUCK_HOME/remote/tailscale/` (`0700`, TS-05.R5), and the node is
  not ephemeral so pairings and its address survive restarts. It starts when `remote_enabled` is
  true at startup or when the person turns it on, and is closed with `Server.Close` when turned off or
  at shutdown. Enable/disable transitions are generation-scoped so a late start from a superseded
  generation closes itself instead of publishing state (INV §4, INV §5), and a new generation starts
  only after the previous node has closed so two nodes never share the state directory. `tsnet` log
  output is routed through Chuck's logger with R12's redaction, and the node runs in Tailscale's
  no-logs mode (`TS_NO_LOGS_NO_SUPPORT`) so it uploads nothing to Tailscale's log service.
- **R3 — Connection state is derived, not guessed.** The subsystem maps
  `StatusWithoutPeers().BackendState`/`AuthURL` and `ListenTLS` prerequisite errors to exactly
  `off`, `needs_login` (with the auth URL), `starting`, `on` (with `https://<CertDomains[0]>`), or
  `unavailable` with reason `magicdns_disabled`, `https_disabled`, `node_error`, or
  `listener_error`. It publishes each change as one `remote_update` SSE event on the loopback stream
  only and answers `GET /api/remote` with the same state (TS-03.R46). The auth URL is shown to the
  desktop only; it is never sent to a phone.
- **R4 — The tailnet listener has its own guard and shares handlers.** `ListenTLS("tcp",
  ":443")` feeds a second `http.Server` whose chain is: remote guard → device authentication →
  allowlist → the same handler functions the loopback mux uses (INV §2). It never passes through
  `localOnly`, and the loopback mux never passes through the remote chain (TS-05.R23). The remote
  guard requires `Host` to equal the node's certificate domain, requires a present `Origin` to equal
  `https://<that domain>`, requires `Origin` on every non-GET request, and requires `WhoIs` to
  resolve the peer; anything else is `403`. `ListenFunnel` is never called.
- **R5 — The phone API is an explicit allowlist.** One table in `internal/server` names
  every method and path pattern reachable on the tailnet listener; a route not in it answers `404`
  with code `remote_route_not_available`, whether or not the loopback mux serves it. The table
  contains only what FS-20 needs: health, capabilities, and the SSE stream; session list, detail, and
  transcript reads; `prompt` (POST/GET/DELETE), `steer`, `cancel`, `stop`, `resume`, and
  `permission`; `POST /api/sessions` for Ask Chucky; task list/detail/create and
  `cancel`/`result`/`retry`/`rearm`; pipeline run list/detail/start and
  `continue`/`retry`/`replace`/`repair-cleanup`/`stop`; read-only project, role,
  pipeline-template, and configuration (`GET /api/config`, for notification preferences) reads; and
  the phone routes of R8/R9/R10. It never contains `/mcp`, `/api/hook`, the terminal WebSocket, the
  directory picker, any config or federation write, archive, annotations, clone, switch runtime,
  rename, identity, group release, signals, layout, worktrees, any `/api/remote` management route,
  or the backend catalog (its backend and model `env` may hold keys): the phone omits runtime fields
  and the Mac resolves the defaults the desktop New Agent form preselects; for a pipeline start the
  tailnet listener fills the standing owner and every dedicated coordinator with that default
  before the shared handler validates the run. A test enumerates the
  loopback route inventory and fails when a route is neither allowlisted nor explicitly denied
  (INV §10). Unauthenticated GETs outside `/api/` reach only the phone app's static files (R14).
  R15–R17 supersede only the annotation, pipeline-replacement-runtime, and re-arm-value
  restrictions in this item; the full backend catalog and its secrets remain denied.
- **R6 — Remote requests cannot widen permission policy.** A launch or task-creation body
  arriving on the tailnet listener may not carry a per-launch permission-bypass override or any
  field the phone's FS-20.R15 forms do not set; such a body is rejected with
  `remote_field_not_allowed` before any process work. Every authenticated non-GET tailnet body is
  buffered to at most 1 MiB before any route filter or handler runs; a larger one is
  `413 remote_body_too_large` (INV §16). Effective permission policy still composes
  global and role policy exactly as TS-05.R9 defines. Every accepted remote mutation is attributed to
  its device id in the server log.
- **R7 — A device credential is a hashed, sliding, node-bound cookie.** Pairing mints a
  32-byte random token; SQLite stores only its SHA-256 hash with the phone's `Node.StableID` and
  login from `WhoIs` (TS-02.R37). The phone receives it only as the cookie
  `__Host-remote_device` (`Secure`, `HttpOnly`, `SameSite=Strict`, `Path=/`, `Max-Age` 400 days).
  Authentication hashes the presented cookie, finds the device, and requires the request's `WhoIs`
  `StableID` to equal the stored one; a mismatch is `401 remote_device_mismatch` and is not treated
  as a revocation. A valid cookie older than one day is re-issued on the response so an active phone
  never reaches the browser's cookie cap (FS-20: pairings do not expire). `last_seen_at` is written
  at most once a minute per device. Tokens never appear in URLs, SSE, API bodies, or logs.
- **R8 — Pairing is a desktop-issued, single-use code claimed atomically.** A loopback-only
  `POST /api/remote/pairings` creates the only outstanding code (a new one invalidates the previous):
  8 characters from an unambiguous alphabet, valid for five minutes, held in memory only. The QR
  encodes `https://<domain>/pair#<code>` so the code stays in the fragment and never reaches request
  logs. The phone posts `{code, name}` to `POST /api/remote/pair` (the only unauthenticated
  non-static tailnet route); a match atomically claims the code (INV §5) and creates a pending
  request surfaced to the desktop through `remote_update`; at most one request waits, and a newer
  claim declines an older one. Five failed attempts invalidate the current code, and ten failures
  from one peer node within five minutes answer `429 remote_rate_limited`. Failure tracking prunes
  expired windows on every claim and remembers at most 256 peer nodes, evicting the oldest window
  when full. The desktop answers
  through loopback-only `POST /api/remote/pairings/{id}/allow|decline`; allow commits the device row
  first (INV §15). The phone long-polls `GET /api/remote/pair/{pending_id}` (up to 20 seconds per
  request) with the pending id as its bearer of that wait, from the same peer node; the response
  that reports `allowed` sets R7's cookie exactly once. Declined, expired, or reused codes return
  `remote_pairing_invalid` without revealing which. The tailnet request log redacts the pending id.
- **R9 — Device management is desktop-only; self-service is phone-only.** Loopback-only
  routes list devices (id, name, paired/last-seen times, notification state — never token hashes,
  node ids, or push endpoints), rename, and revoke. Tailnet routes under `/api/remote/self` let a
  paired phone read its own name, notification state, and the VAPID public key, rename itself,
  unpair itself, and set or clear its push subscription. Revoke and
  unpair delete the device row and cancel that device's open requests and SSE streams through a
  per-device context registry, closing them within one second (INV §4).
- **R10 — One server-side attention definition feeds Home and push.** A single helper
  classifies FS-20.R11's **Needs you**, **Moving**, and completion items from the agent snapshot,
  pending permissions, tasks, and pipeline runs. `GET /api/remote/home?since=<time>` returns the
  three lists; the phone refetches it on relevant SSE events (debounced) and keeps `since` in its own
  storage. The push sender uses the same helper's transitions, so Home and notifications cannot
  disagree about what needs the person (INV §2).
- **R11 — Push is standard Web Push sent from the Mac.** Delivery uses RFC 8030 with
  RFC 8291 `aes128gcm` payload encryption and RFC 8292 VAPID. The VAPID key pair is generated on
  first need into `$CHUCK_HOME/remote/vapid.json` (`0600`). A subscription's endpoint must be
  `https` on a known browser push-service host (Google FCM, Apple `*.push.apple.com`, Mozilla
  autopush, Microsoft WNS) or it is rejected, so a phone cannot make the Mac post to arbitrary URLs.
  Sends leave over the Mac's ordinary internet connection, not the tailnet. The payload is at most
  4 KiB of `{title, body, tag, url}` built only from FS-20.R19's fields; `tag` is the project or run
  so the service worker replaces rather than stacks (FS-20.R20), and it also sets the RFC 8030
  `Topic`. The first new item for a tag sends at once and opens a 10-second window; items arriving
  inside it send once as a summary when it closes. Only transitions notify: the first evaluation
  after start records what already needs the person without sending, and nothing sends while remote
  control is off. Remote enablement, mutes (FS-02.R24), and the per-device switch are reread before
  every send attempt, including each retry; a queued note keeps its items' mute types for that check,
  and a summary is dropped only when every item it covers is muted. A queue of 64
  with one worker sends; a `404`/`410` marks that endpoint's subscription expired (FS-20.R28), other
  failures retry after 2, 4, and 8 seconds and are then dropped and logged without payload or
  endpoint. The VAPID `sub` claim is the project's https URL, which Apple requires and which does
  not disclose the person's tailnet name. Verified against `webpush-go` v1.4.0.
- **R12 — Remote secrets follow TS-05.R7.** Device tokens and hashes, pairing codes,
  pending ids, push endpoints and keys, the VAPID private key, and `tsnet` node keys never appear in
  logs, error bodies, SSE, or API responses.
- **R13 — Keep-awake is a supervised `caffeinate` child.** When `keep_awake` is true and
  the work-active predicate holds (any agent `busy`, any pending permission request, or any pipeline
  run `queued` or `running`), one owner goroutine runs `/usr/bin/caffeinate -i -w <server pid>` and
  kills it when the predicate clears, the setting turns off, or the server stops; `-w` ends it if the
  server dies. It never uses `-d`, `-s`, or display assertions. Off macOS the setting reports
  unavailable.
- **R14 — The phone app is a second embedded UI entry.** `ui/remote.html` and
  `ui/src/remote/` build in the same Vite project and embed with the desktop bundle (TS-08.R73). The
  tailnet listener serves the phone entry for every app path, its web-app manifest, and its service
  worker at `/sw.js`; it never serves the desktop bundle, and the loopback server never serves the
  phone's files. The phone
  app reuses `ui/src/api` schemas and client (TS-02.R11 lockstep) and uses a plain `EventSource`
  with its cookie; it does not use the desktop SharedWorker.
- **R15 — Runtime choices use a secret-free phone projection.** A paired phone may read
  `GET /api/remote/runtime-options`, which projects only configured backend ids/names and model
  ids/names with their allowed efforts, default effort, and fast-mode support (true only where the
  shared fast validator would accept it). It never projects
  backend type, environment, credentials, executable paths, credential-check detail, or federation
  configuration. The phone may submit one of those assignments to pipeline orchestrator
  replacement, whose tailnet body admits only `revision` and `orchestrator`; the shared launch
  validator re-reads current configuration and rejects an unknown or unsupported
  backend/model/effort/fast combination before changing the run (FS-20.R31).
- **R16 — Annotation delivery is allowlisted for paired phones.** The tailnet route table
  includes `POST /api/sessions/{id}/annotations` and its read-only validation preflight for
  FS-20.R32. The remote chain bounds its body and admits only the shared request's top-level fields (`annotations`,
  `overall_instruction`, `target`, `command_id`, `omit_source_record`) before the shared FS-13 validation and commit-before-delivery
  path; it adds no phone-only annotation representation or delivery mechanism.
- **R17 — Remote Re-arm has the desktop's value authority.** A paired phone may submit
  any complete arm set that the existing `POST /api/tasks/{id}/rearm` handler accepts under
  FS-16.R15/R23, not only the current set or an empty set. The remote chain bounds and
  schema-validates the request, while the shared handler remains the one graph/state validator
  (FS-20.R30).
- **R18 — Phone transcript reads are windowed.** `GET /api/sessions/{id}/transcript` accepts `limit`
  (clamped to 1,500) and `before_seq`; a windowed read streams the file and retains at most that
  many events and about 2 MiB of event payload, answering `{agent_id, events, has_more,
  pending_permission, latest_assistant}`. The newest unresolved permission request and the latest
  top-level assistant reply are derived from the whole session in constant space, so they survive
  the window boundary. A tailnet read is always windowed (1,500 events by default); a loopback read
  without `limit` or `before_seq` keeps the unwindowed `{agent_id, events}` shape (FS-20.R13, INV
  §16). A tailnet read folds each uninterrupted run of `assistant_text` events of one activity into
  one event with the first fragment's `seq` and `ts` before either bound is applied, so a window
  counts whole messages and starts at one. Folded text is charged at its JSON-escaped size before
  admission. A folded payload that would cross the window byte bound continues at the next durable
  fragment (INV §16). `since_seq` and `before_seq` select durable events
  before folding. Loopback reads never fold: their events and cursors are the durable sequence
  (TS-03.R67). The phone asks for 500 events for the live window, which every refresh of a streaming
  reply reads again, and 1,500 for an older or recovery window. While older windows are shown the
  live window is read from its anchor inclusive (`since_seq` = anchor − 1), so a message that opens
  there is replaced whole as it grows. The phone holds at most one prefetched older window outside
  the shown history and discards it with the shown older windows on a revision change, agent change
  or rebase. Shown history is admitted one bounded window per selection, never exceeds the
  conversation, and is released with the screen. The phone serializes older, prefetch and
  gap-recovery reads and cancels obsolete reads when their history is discarded. The observed live
  window may hold its previous response during refresh, and superseded cache entries are released
  when unobserved. Live events that slip out of the window while older windows are shown join the
  shown history. Phone transcript responses include turn outcomes and omit fork affordances. The
  phone bridges a gap to the last contiguous event, rereading that event inclusively to pick up a
  reply that grew. Each gap recovery is bounded to three windows, and rebases visibly to the latest
  window if that bound cannot reconnect retained history.
- **R19 (shipped 2026-10-02) — The phone mirrors the desktop dashboard from existing data.** Phone routes
  are `/` (project dashboard), `/project/{id}`, `/agent/{id}`, `/run/{id}`, `/phone`, and `/pair`;
  `/new`, `/task/{id}`, and any other path render Home. Home and the project page are derived in the
  browser from the SSE agent snapshot the phone already hydrates, `GET /api/projects`, and R20's
  home response; no new server read is added. The desktop's project-card derivation in
  `ui/src/features/dashboard/ProjectDashboard.tsx` — active-project filtering, unavailable-project
  detection, agent counts, per-state summary, and project ordering — and the card grid's agent
  ordering (FS-02.R45) move into one pure helper under `ui/src/` used by both entries, so the phone
  cannot drift from the desktop's rules (INV §2). Agent rows reuse `AgentState` fields
  (`name`, `role`, `backend`, `model`, `state`, `detail`, `running`, `archived`, `clone`,
  `fast_available`); an agent or project that becomes archived or removed in that snapshot drives
  FS-20.R39's state on an open screen (FS-20.R33/R34/R39).
- **R20 (shipped 2026-10-02) — Home attention narrows to agents and runs.** R10's single helper keeps
  classifying agent and pipeline-run attention but no longer reads tasks, and stops producing the
  agent/task **Moving** and every **Since you last looked** item. `GET /api/remote/home` takes no
  `since` and returns `{needs_you, active_runs}`: `needs_you` as before minus task items, and
  `active_runs` the non-terminal runs R10 classified as moving, each with its project and stage
  position, which the project page filters by project. The push sender keeps using the same
  helper, so task `interrupted`/`dependency_failed` transitions stop producing pushes and no push
  URL names `/task/`; agent and run pushes are unchanged (FS-20.R18/R33/R40, INV §2). The phone
  drops its stored `homeSeenAt` key.
- **R21 (shipped 2026-10-02) — The tailnet allowlist follows the new phone surface.** R5's table changes
  as follows; every change keeps the existing guard, device authentication, 1 MiB body bound, and
  shared handler, and the inventory test continues to fail on an unclassified route (INV §10):
  - `POST /api/sessions` admits `role`, `project`, `name`, `backend`, `model`, `effort`, and
    `fast`; `interface`, `driver`, `group`, permission-bypass, resume, and every other field stay
    `remote_field_not_allowed`. The shared launch validator resolves omitted runtime fields to the
    desktop defaults and rejects an unknown or unsupported backend/model/effort/fast combination
    before any process work (FS-20.R35, R6);
  - added: `POST /api/sessions/{id}/rename` admitting `name`; `POST
    /api/sessions/{id}/session-config` admitting `effort` and `fast`; `POST
    /api/sessions/{id}/switch-runtime` admitting `backend`, `model`, and `effort` (never `interface`
    or `driver`); bodiless `POST /api/sessions/{id}/clone` and `POST /api/sessions/{id}/archive`
    with no field filter, like `stop`; `GET /api/sessions/{id}/files` and `GET
    /api/sessions/{id}/commands`; and `GET /api/sessions/{id}/file` behind R22 (FS-20.R36/R37);
  - moved to the denied set: every `/api/tasks` route (`GET` list/detail and `POST` create,
    `cancel`, `result`, `retry`, `rearm`), superseding R17 and R5's task entries (FS-20.R40).
    Annotation's new-task target keeps working because the shared annotation handler creates its
    task server-side;
  - still denied: `POST /api/sessions/{id}/restore`, `GET /api/sessions/{id}/messages`,
    `file-search`, `available-commands`, archive reads, worktree routes, and the backend catalog
    (FS-20.R16/R38).
  Each accepted remote mutation stays attributed to its device id in the server log (R6).
- **R22 (shipped 2026-10-02) — Remote file reads use agent tracking and project sharing.** Phone transcript
  file actions and Files list actions share the saved-tab reader in a viewport-filling native
  modal dialog. Back dismisses the dialog without deleting tab descriptors; the underlying
  transcript/list stays mounted. The native dialog contains focus and supports Escape.
  Reading controls and tab selection live in the compact header's File options disclosure.
  A link or saved descriptor whose path normalizes to a tracked row reads by that row's spelling.
  The Files response may include the session's resolved `workspace_root` when it lists
  tracked files. The phone uses it to match absolute workspace links and saved tabs to
  relative tracked rows. The root is a matching hint and grants no file read authority.
  The dialog opens only after the saved set admits the file; a refusal keeps the current view
  scrollable and shows the limit notice there. For tracked reads, the tailnet chain wraps the
  shared `handleFileRead` with a filter that answers `404
  remote_file_not_tracked` unless the `path` query is byte-equal to the `path` column of a
  `tracked_files` row for that `{id}` — the value `GET /api/sessions/{id}/files` returned. The
  filter resolves directory aliases (for example `/var` → `/private/var`) and classifies the
  resource namespace while opening the resolved directories without following links. For an
  ordinary tracked file, both the read and the revision probe check and open the final entry
  relative to the classified parent descriptor. A final symbolic link is refused as
  `remote_file_not_tracked` without reading. Loopback reads keep FS-03.R64's link-following
  behaviour. The chat-interface gate, size limit, UTF-8 check, and response shape stay those
  of TS-03.R48/TS-05.R24. The filter admits by the tracked-path index and adds no durable access
  record (FS-20.R37).
  FS-20.R65 adds project resources to both conversation file and local-image reads. For an
  absolute request in the shared resource namespace, derive the project from the agent record,
  require its canonical shared folder prefix and a clean root-relative remainder, and open
  through TS-05.R30. Apply this rule before consulting `tracked_files`; a failed resource read
  never falls through to the tracked reader. A tracked path whose resolved parent lies under the
  resource namespace by directory identity (a case alias or symlinked ancestor) follows the same
  rule: its own project opens read-only through TS-05.R30, and any other refuses as
  `remote_file_not_tracked`. Use the existing read-only snapshot and image
  response formats and bounds. The project browser routes stay desktop-only.
- **R23 (shipped 2026-10-02) — Runtime options carry the desktop defaults.** R15's projection adds
  `default` (true on the one backend the launch resolver treats as default, FS-01.R5) and
  `default_model` on each backend, still projecting no type, environment, credential, path, or
  federation data. The phone's New agent and Switch runtime pickers preselect from these values and
  the agent's current runtime respectively; effort defaults to the model's `default_effort`
  (FS-20.R35/R36).

- **R24 — Paired phones gain only the confirmed group controls.** Extend R21's
  launch field allowlist with `group`. Allow existing `POST /api/sessions/{id}/identity` only
  with a required string `group`; reject name, project, role, runtime and all other fields with
  `remote_field_not_allowed`. Allow TS-03.R57's project-scoped group stop/archive routes with
  exactly the required string `group`, rejecting all other fields. The old global
  `/api/groups/{group}/release` route is removed from both listeners and the route inventory.
  All use R4's guard,
  device authentication, R6's 1 MiB body bound/device attribution and the shared desktop services
  and group validator. No phone-only persistence or broad identity/config access is added.
  Archive reads, Restore and layout writes remain denied. Inventory tests independently cover
  the new route producers and rejection of forbidden fields, revoked/unpaired devices and global
  group release's absence. This narrowly supersedes R5/R21's group and identity exclusions.

- **R25 — Paired phones may change only appearance configuration.** Supersede
  R5's configuration-write exclusion for `PUT /api/config` with only `appearance_skin`
  admitted by the existing body field filter. Use the shared partial-merge handler and built-in
  skin validation; every other config field is rejected before mutation. Authentication,
  Origin/Host guards, body bounds and device attribution remain mandatory.

**R26 (implemented 2026-10-13) — Phone attachment transport is a narrow allowlist extension.** For
FS-03.R81–R86/TS-03.R62–R63, admit multipart only on the existing prompt/steer routes; share the
same bounded stream parser and capability validation as loopback after device/Origin/Host guards.
This supersedes only R6's uniform buffering clause for those multipart actions. The current
1 MiB JSON-body guard remains for other routes; only those two multipart actions get
the 26 MiB limit. Do not `ReadAll` a multipart body through the JSON field filter. Allowlist the
owned attachment byte read and explicit local-image read, with R22's tracked-workspace or project
shared-root checks for local paths and TS-05.R26's ownership checks for uploaded copies.
Use shared error mapping and API schemas; no unauthenticated byte endpoint or broader arbitrary
host-file access is introduced. Device revocation and remote disable block subsequent image reads
and sends. Native phone picker/paste limitations report capability honestly without hiding Send.

- **R27 — The phone observes existing SSE heartbeats for foreground liveness.**
  Extend the plain phone EventSource owner in `ui/src/remote/connection.ts` (R14), without a new
  transport, endpoint, heartbeat packet or desktop change. Observe the existing dispatched `ping`
  every 10 seconds (`internal/server/sse.go`, TS-03.R7); record receipt time without bumping view
  revisions or triggering queries. Reset connection-scoped liveness/hydration state on every open
  (INV §1), including any browser reopen. While visible, use one rearmed 25-second deadline rather
  than periodic polling to detect a silent stall; a new connection gets a 25-second opening budget
  and, on open, replace its opening deadline with a separate 25-second snapshot-completion
  budget that pings cannot extend and only completed hydration clears. The
  timeout callback checks actual visibility and current generation before acting.
  `visibilitychange` to visible, visible `pageshow`, and visible `online` invoke the same liveness
  check. An open, hydrated source with a ping received within 25 seconds is kept without a health
  request or replacement; an active opening/hydration attempt keeps its remaining deadline.
  A source with expired liveness or a closed source enters R28 recovery. A replacement must hydrate
  even if a late ping arrives on the discarded stream. Browser suspension can delay JS execution;
  recovery is evaluated when execution resumes, not promised while the browser is frozen.
- **R28 — One foreground owner controls phone recovery and retry.**
  Close a failed/stale EventSource before replacement so the server's `retry: 2000` cannot run a
  competing native retry loop. Serialize one recovery attempt (pairing check followed by stream
  opening/hydration); concurrently allow at most one source, one health request, and one
  liveness/retry deadline per phone page. Use the existing authenticated `GET /api/health`
  pairing/reachability check with an abortable five-second timeout. Health success never sets
  `connected`; only the new generation's
  `__hydrated__` marker does. A first detected loss may attempt recovery immediately; failure of that
  attempt schedules retries after 5, 10, 20, 40, then 60 seconds, capped at 60 until success.
  Opening, partial hydration and duplicate lifecycle signals do not reset the failure count;
  completed hydration does. A genuine hidden-to-visible or offline-to-online transition may
  advance one scheduled attempt, but repeated signals in that transition do not defeat backoff.
  A failed health read follows the existing unreachable/error classification; 401 closes the source,
  shows unpaired and stops recovery. On hidden, cancel deadlines and abort an in-flight health
  check, preserve backoff and cached state, and close a failed or not-yet-hydrated source; a healthy
  hydrated source may stay open. Errors on a hidden source close it without starting checks/retries.
  Foreground resumes the owner; `pagehide`, app teardown, explicit disconnect and unpair release its
  timers, source and abort controller; closing a hydrated source there moves `connected` to
  `reconnecting`, so cached state gates actions until a replacement hydrates. Source callbacks, fetch completions and deadlines must match
  the current generation so old work cannot reopen access or replace newer state (INV §4/§5).
- **R29 — Recovery refreshes server state without remounting phone screens.**
  Startup, post-pairing and recovery share R27/R28's connection owner; use `checking` only for the
  initial page, and `reconnecting`/`unreachable` during recovery so `PhoneApp` keeps its Shell and
  route mounted. Reuse the existing staged agent snapshot, `__hydrated__` replacement, open
  transcript revision/fence refresh and TS-08.R103's ephemeral reasoning reset. Preserve last-known
  view data until the new snapshot/read settles; coalesce snapshot-driven view revisions rather
  than refetching on every hydration row, and refresh active query families through the existing
  query client without creating a second focus/reconnect fetch path. Heartbeats are never view
  refresh signals. Coalesce streamed `new_message` transcript/held-prompt refresh signals into
  fixed 250 ms windows, including a trailing refresh after the final message; continuous output
  must not postpone refresh indefinitely. Keep one shared timer and at most one pending signal per
  known agent; discard pending signals when the stream closes, since hydration refreshes open
  conversations. Preserve agent/project/run ownership of draft/form state; a refreshed run revision
  must not remount an entered replacement form (currently `ReplaceForm key={rev}`), and stale
  selections remain available for the existing server refusal rather than silently replacing input.
  Preserve the visible transcript message identity and viewport offset across refresh/bridge
  projection, including changes in rendered row height; do not restore an obsolete anchor after
  the person scrolls/navigates. Keep R18's bounded history and explicit gap fallback, browser-local
  text/attachment draft stores, ordinary archival/removal semantics and mutation delivery rules.
  No recovery code sends, steers, retries a mutation or clears unsent input.
- **R30 (planned) — Verify connection recovery and its resource bounds.**
  FS-20.A22–A25 cover healthy-return reuse, silent foreground/background stalls, complete and
  incomplete hydration, expired health checks, outage backoff, hidden pauses, duplicate signals,
  revocation, obsolete callbacks, teardown and page-cache restore behind a delayed health read
  (actions gated until the replacement snapshot completes) with fake clocks/EventSources; stream tests retain
  snapshot pruning and transcript catch-up assertions. Screen/browser checks exercise route/tab,
  entered form, text/attachments and rendered message-anchor retention as current state changes.
  Request-count checks prove pings make no queries/reconnects and prolonged outages obey the retry
  schedule. Documentation-only design does not claim runtime or battery measurements; actual paired
  iPhone/Android background testing remains required by A22. Closure uses the applicable TS-06
  frontend/remote matrix, including generated embed output, after implementation.

- **R31 — Annotation parity reuses the existing paired-phone authority.** FS-20.R55
  uses R16's existing delivery/preflight endpoints with the same `annotations`,
  `overall_instruction`, `target`, `command_id` and `omit_source_record` fields,
  TS-03.R14/R49/R74/R75 validation, commit-before-delivery,
  structured errors, and TS-02.R14/R38 transcript records. No phone-only representation, route,
  body-limit change or migration is introduced. File capture consumes only a successful R22
  tracked-file response; sending its point-in-time excerpt/path does not reread that file or confer
  new read authority. Preserve the exact tracked-path query on Reload even when the response path
  is normalized. New-task configuration uses the already allowlisted normal chat launch fields
  and R15/R23's secret-free runtime projection, without terminal/worktree/config access. Maintain
  device attribution and the independent route-inventory/field-filter tests, including denied
  untracked, cross-agent tracked-only and final-component-symlink reads; all anchor variants and
  preflight failures are exercised through the authenticated remote chain. Explicit source-record
  omission follows TS-03.R75 and TS-02.R60, including successful zero-sequence receipt replay.
  Remote record and
  formatter checks compare actual source events and recipient prompt/mail content, not only
  successful HTTP status. TS-08.R133–R136 own the shared UI orchestration and browser/device gates.

- **R32 — Paired phones can read live command suggestions.** For FS-20.R57, allow
  `GET /api/sessions/{id}/available-commands` through the R4 guard and device authentication
  and the R5 allowlist. This supersedes R21 for this GET only. Reuse the TS-03.R24 handler and
  its existing per-agent response and typed errors. A paired device can read the named running
  chat agent's bounded TS-04.R24 snapshot of provider-advertised names, descriptions and optional
  input hints. The phone composer requests its active agent's TS-03.R95 projection. The read does
  not invoke a command, wake an agent, read skill files or persist metadata. Keep workspace `file-search`
  denied and tracked-file reads under R22. Verify the real remote route with paired, unpaired
  and revoked devices, populated and empty snapshots, and unknown, stopped and non-chat agents.
  Assert that workspace `file-search` still returns the remote route refusal (INV §2/§10/§11/§14/§17).

- **R33 (implemented 2026-12-02) — Paired phones answer questions.** For FS-20.R63, add
  `GET` and `POST /api/sessions/{id}/question` (TS-03.R97) to the R5 allowlist under the R4 guard and device
  authentication. Paired devices use the same handler, validation and single-winner claim as the
  desktop. In R10's attention helper, an agent with a pending question gets the new reason
  `agent_question` (**has a question**) with the opaque question id, including while an
  async question's agent keeps working. The existing `question` reason stays for `waiting_input`
  with nothing pending, and a pending permission takes precedence. Push uses `question_required`
  with R18-style minimal text, muted under `permission_required`. R13 keep-awake counts pending questions. Verify the route with paired, unpaired
  and revoked devices, a race lost against the desktop, and push text that contains no question
  or answer (INV §8/§14/§22).

- **R34 (planned) — Paired phones manage queued chat entries on the prompt resource.** Add
  only `PATCH /api/sessions/{id}/prompt` to the existing R5 allowlist under R4. Extend R26's
  authenticated prompt attachment budget to that exact method and path for multipart Save.
  Use the same validation and receipt claims as desktop (TS-03.R99). The draft handoff
  acknowledgement and release use the already allowed prompt `DELETE`. Exercise authorized,
  unpaired and revoked devices, the upload limit and a revision race against desktop.

- **R35 (fixture-backed) — Paired phones can stop qualified Antigravity background commands.**
  Allow `POST /api/sessions/{id}/background-task-stop` with `task_id`, `generation` and optional
  `activity_id` through the paired-device guard and bounded JSON filter. Reuse TS-03.R44
  and TS-04.R134's live target claim and terminal evidence. Phone requests require the
  qualified Antigravity route. Packaged provider activation follows FS-09.A56/A64.

- **R36 — A phone chat clears the new-reply marker.** Allow `POST /api/sessions/{id}/opened` with only
  `replied_at` through R4 and R5 (FS-02.R92, TS-03.R101).

## 3. Interfaces & data shapes

Loopback-only: `GET /api/remote`, `PUT /api/remote` `{enabled, keep_awake}`, `POST
/api/remote/pairings`, `POST /api/remote/pairings/{id}/allow|decline`, `GET /api/remote/devices`,
`PATCH|DELETE /api/remote/devices/{id}`. Tailnet-only: `POST /api/remote/pair`, `GET
/api/remote/pair/{pending_id}`, `GET /api/remote/home`, `GET /api/remote/runtime-options`,
`GET|PATCH|DELETE /api/remote/self`,
`PUT|DELETE /api/remote/self/push`. SSE `remote_update` (loopback) signals a change to the
`GET /api/remote` view; the desktop refetches it.

`GET /api/remote` and `PUT /api/remote` → `{state, reason?, auth_url?, address?, keep_awake,
keep_awake_available, pending_pairing?: {id, name, login?, requested_at}, devices: [{id, name,
paired_at, last_seen_at, notifications: on|off|expired}]}`. `POST /api/remote/pairings` → `{id,
code, qr_url, qr_svg, expires_at}`; `qr_svg` is a self-contained SVG rendering of `qr_url`, so the
desktop needs no QR library. `GET /api/remote/home` → `{needs_you, moving, since_last}` of `{kind:
agent|task|run, id, title, project, state, reason, agent_id?, stage?, outcome?, since}`; run
summaries carry `stage_number`/`stage_count` for the stage position. `GET /api/remote/self` →
`{id, name, notifications, vapid_public_key}`.

Shipped (R20): `GET /api/remote/home` → `{needs_you, active_runs}` with the same item shape and no
`since` parameter.

`GET /api/remote/runtime-options` → `{backends: [{id, name, default, default_model (R23), models:
[{id, name, efforts, default_effort?, fast}]}]}`, sorted by id; the existing annotation and
pipeline Replace request/response shapes remain shared with loopback and gain only the R4 guard,
device authentication, allowlist, and bounded-body enforcement on the tailnet listener.

Persistence is defined in TS-02.R37; route inventory in TS-03.R46; security boundary in TS-05.R23;
build and dependency pinning in TS-06.R27; the phone bundle in TS-08.R73.

## 4. Invariants

INV §1 (phone reconnect liveness/hydration reset), INV §2 (one attention helper; shared handlers
across listeners), INV §4 (node and device-stream teardown), INV §5 (pairing claim and enable/disable
generations), INV §8 (bounded, in-vocabulary
phone and push data), INV §10 (allowlist wiring test), INV §14 (every route guarded — the tailnet
listener by R4's guard), INV §15 (commit device rows before releasing cookies or push sends),
INV §16 (bounded pairing attempts, push queue, and coalescing).

## 5. Deviations & open decisions

- R31 shipped 2026-10-17; `TestRemoteAnnotationParityCoversAnchorsPreflightAndContent` covers
  every anchor kind, preflight refusal and recipient/source content through the remote chain.
  FS-20.A27's paired-device gates remain owed.

- R27–R29 shipped 2026-10-14 (phone connection recovery). R30's
  fake-clock connection tests and the phone-width `phone-render.mjs --recovery-check` journey
  (with CSS scroll anchoring disabled, as on iOS Safari) pass; R30 stays planned until paired
  iPhone/Android background-return receipts exist.

- R26 was approved 2026-10-12 and implemented 2026-10-13. Rendered browser journeys verify picker,
  paste where supported and explicit recovery. The embedded-server authenticated TLS journey
  verifies multipart delivery, owned-image reads, reload and archive behavior on the paired
  allowlist. Larger multipart admission applies only to existing authenticated prompt/steer actions;
  physical-phone and real-tailnet operation are not claimed.

- R24 shipped 2026-10-10 as the paired-phone group mutation extension with TS-03.R57.

- Tests use a fake listener and fake `WhoIs`; the real tailnet, certificate issuance, and real push
  services are covered only by FS-20's manual gates.
- Face ID or fingerprint app lock and native apps are out of scope (FS-20 §6).
- Local browser passes use `CHUCK_DEV_FAKE_TAILNET=localhost:<port>` with a `dev`-tagged build
  (`internal/server/remote_dev.go`): a self-signed HTTPS listener with one fixed peer standing in
  for the node. Release builds never contain it.

## 6. Traceability

- Node and state: `internal/remote/remote.go`, `tsnet.go` (fake-node tests in `remote_test.go`,
  including rapid-toggle `-race`).
- Listener chain and allowlist: `internal/server/remote_routes.go`, `routes.go` (`routeTable`),
  `spa.go`; tests `remote_routes_test.go`, `spa_test.go`. Pipeline-start defaults (R5):
  `withDefaultPipelineRuntimes`; test `TestRemotePipelineStartUsesMacDefaults`.
- Pairing and devices: `internal/server/remote_pairing.go`, `internal/state/remote_devices.go`.
- Attention and Home: `internal/server/remote_home.go`, `state.ListAttentionTasks`.
- Runtime options (R15): `handleRemoteRuntimeOptions` in `internal/server/remote_home.go`; tests
  `TestRemoteRuntimeOptionsAreSecretFree`, `TestRemoteReplaceValidatesChosenRuntime`. Annotation
  (R16): `TestRemoteAnnotationUsesSharedDelivery`. R17 is superseded by R21; task denial:
  `TestRemoteDeniesEveryTaskRoute`. Allowlist and tracked-file reads (R21/R22):
  `TestRemoteAllowlistAndFieldFilter`, `TestRemoteTrackedFileRead`. Transcript window (R18):
  `internal/server/transcript_window.go`; tests in `transcript_window_test.go`.
- Push: `internal/remote/push.go`, `internal/server/remote_push.go`.
- Keep-awake: `internal/remote/keepawake.go`, `internal/server/keepawake.go`.
- Phone app: `ui/remote.html`, `ui/public/remote-*`, `ui/src/remote/`, `ui/src/styles/remote.css`.
