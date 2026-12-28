# TS-05 — Security & trust boundaries

**Status:** Partial
**Code:** `internal/server`, `internal/config`, `internal/configsource`, `internal/runtime`, `internal/messaging`, `internal/backend`, `internal/contextref`
**Absorbed:** [`agent-dashboard-prd.md`](../../archive/agent-dashboard-prd.md), the [phase archive manifest](../../archive/phases/README.md), and [`INVARIANTS.md`](../../features/INVARIANTS.md) §14

## 1. Scope

This spec defines Chuck's local threat model, network and browser boundary, producer identity,
context authorization, filesystem protections, path validation, process environment policy, and
secret/redaction rules. Chuck is a personal local tool, not a multi-user or remotely exposed
service.

## 2. Design & constraints

**R1 — Reachability is loopback-only.** The server binds `127.0.0.1`; runtime listener validation
fails closed on a non-loopback address. There is no supported `0.0.0.0` or remote mode.

**R2 — Browser requests are origin constrained.** A middleware around the entire mux rejects
non-local Host headers and non-local Origin headers before `/api`, `/mcp`, terminal WebSocket, or
static handling. Origin-less local CLI clients remain allowed; the configured Vite dev origin is
allowed in development.

**R3 — Loopback is not authentication.** The dashboard API has no user login/token. Any process
running as a caller able to connect locally can read and drive the API. This accepted product
boundary must be disclosed; adding API authentication is a future product/security delta.

**R4 — Producers have scoped unforgeable identity.** Hook and MCP writes require per-launch random
tokens bound server-side to an agent and launch generation. Tokens are not accepted from query
parameters, not logged, and are invalidated on stop/crash/switch.

**R5 — Chuck creates owner-only files.** `$CHUCK_HOME` and newly created subdirectories are
`0700`; newly created/rewritten configs, database, transcripts, registrations, tokens, and caches
are `0600`. Startup tightens the home directory and database, but does not recursively repair an
existing tree.

**R6 — Path policies are boundary-specific.** URL-decoded role/project ids pass strict slug
validation before path construction. Project `cwd` and `add_dirs` deliberately name user-selected
external roots and are expanded/existence-checked, not contained beneath Chuck home. Federation
roots/imports/cache targets use their approved-root and symlink policy from TS-07. Existing
valid-name role/project symlink files are a documented same-user hardening gap.

**R7 — Secrets are values, metadata is not.** APIs/UI may expose configured environment key names,
source paths, provenance, hashes, and health, but never environment values, credential contents,
hook/MCP tokens, or raw native config containing secrets. Logs and error bodies apply the same rule.

**R8 — Child processes inherit the server environment by design.** Launch starts from
`os.Environ()`, removes backend `StripEnvKeys`, then applies backend/model/launch overrides. This
allows arbitrary provider credentials and PATH/HOME/locale at the cost that unrelated host secrets
are visible to agent CLIs. Replacing it with allowlists is a security/product compatibility change.

**R9 — Permission policy fails closed.** Effective skip-permission state composes global, role,
and launch policy. Missing or invalid inputs do not silently enable bypass. Permission resolutions
are scoped to the requesting live agent/tool call and follow TS-04.R4.

**R10 — External content remains untrusted.** ACP text/tool payloads, native config, transcript
lines, CLI stderr, and MCP input are parsed as data and use boundary-specific validation/escaping.
They cannot choose sender identity, HTML execution, or log format unchecked. Existing record/tool
limits remain binding; TS-03 records the missing uniform HTTP-body bound.

**R13** — A project-resources leaf is a Chuck-owned owner-only directory selected
solely by a validated project id under Chuck home; it is never resolved from `cwd`, `add_dirs`,
title, or client input. Chuck rejects an existing resource parent or leaf symlink/non-directory
instead of following it. Its path may appear as non-secret launch/UI metadata, but its contents are
never read into API, SSE, transcript, analytics, or log data merely by this feature.

**R14 — Pipeline controls preserve the local trust boundary.** Pipeline REST routes stay
under the whole-mux Host/Origin guard and have the same unauthenticated same-user authority as the
rest of `/api`. Stage-result and Chucky-proposal MCP calls additionally require the existing
random launch token and server-derived caller identity; a role/id supplied in tool arguments is never
authority. Chucky's exact-payload Save/Start confirmation is a UI interaction guard, not a claim
that a shell-capable same-user process cannot invoke the ordinary CLI/API. Pipeline text is treated
like prompt/transcript content: owner-only and bounded, but not a credential vault or automatically
redacted secret field.

**R15 — Folder selection reveals only the user's explicit choice.** The directory-picker
route remains under the whole-mux Host/Origin guard and has the same accepted same-machine authority
as the rest of the unauthenticated local API (R2–R3). It delegates navigation and visibility to the
standard macOS folder panel and returns only the one absolute directory the person selects; it adds
no directory-listing endpoint, recursive walk, content read, upload, bookmark, recent-path store, or
log field. The command uses the fixed `/usr/bin/osascript` path with fixed script text and no shell,
and cancellation/failure responses disclose neither a selected path nor script diagnostics.

**R16 — Context retrieval is capability-scoped and content-safe.** Every context MCP
operation first resolves the existing per-launch token to caller plus generation. Source creation
accepts only server-derived ownership selectors; no tool argument may name another agent's
transcript, another generation's attempt, a filesystem path, URL, SQLite key, or arbitrary source
payload. Direct grant listing and personal-visibility mutation are recipient-scoped, grant
revocation is grantor-scoped, and reading re-evaluates an effective authorization path for every page. Unknown and
unauthorized reference/grant ids intentionally return the same `context_not_found` result so ids do
not enumerate another agent's context metadata.

Transcript and pipeline reports may contain credentials or other sensitive user material despite
being owner-only data. Context source bytes therefore appear only in the explicit bounded read tool
result: never in list/share results, SSE, activation prompts, mail generated by the feature, status
detail, notification bodies, logs, errors, metrics, or MCP resource lists. Labels/descriptions are
untrusted bounded data and receive the existing structured-output escaping. Cursors confer no
authority and are validated against the separately supplied reference after authorization, and
against the source's own bounds and rune boundaries; malformed, replayed, or altered cursors fail
without source disclosure. Negative tests cover token spoofing, source-id
spoofing, cross-agent list/read/hide/revoke attempts, missing-vs-unauthorized equivalence, and
content-free logs/events (R11, INV §8/§11/§12/§13).

FS-15 §6 deliberately accepts durable direct grants without an owner-management surface or automatic
expiry in the current local, single-user product. Grantor revocation and recipient deletion remain
the only revocation transitions. This avoids additional management and timer wiring; the policy must
be reconsidered if Chuck gains a multi-user trust boundary or evidence shows accidental
sensitive-context sharing is a practical problem.

- **R17** — Every task MCP operation first resolves the existing per-launch token to
  caller plus generation, exactly as R14 and R16 require for pipeline and context operations. A caller
  may report a result only for the task it is currently assigned to and cancel only a task whose
  durably recorded creator is that same stable agent id (TS-10.R20); a task id, assignee, creator,
  reporter role, filesystem path, or SQLite key supplied in tool arguments is never authority. Cancel
  authority follows the stable agent id rather than the launch generation, so a stopped-and-resumed
  agent is the same principal and a person-created task is never agent-cancellable. An unauthorized task and an unknown task are indistinguishable in the response.
  Attaching a reference requires the caller to be able to read it, and the attachment grants the
  assignee a work-derived read route without synthesizing a direct grant. This adds no authentication
  boundary and does not change the same-machine trust model. See TS-10.

- **R18 (planned) — Generation, hooks, and direct actions remain separate security values.**
  Generation is an opaque non-secret lifecycle identifier and remains safe to persist and return.
  Hooks retain an independent cryptographically random credential, while each concrete chat launch
  receives a separate random action credential registered only in memory with server-derived
  `{agent_id,generation}`. The action credential is accepted only by the reviewed narrow transport,
  never argv,
  query, action input, prompt, or frozen session configuration. Action dispatch rechecks the current
  running row and chat interface; terminal processes receive no action variables. Exact-generation
  teardown on failed start, stop, crash, switch, and shutdown revokes action authority. Hook bodies
  cannot select actions and action bodies cannot submit hook events (INV §4/§5/§12).

- **R19 (planned) — Action transport is content-free outside explicit bounded results.** Credentials,
  action inputs, context bytes, and private envelopes are redacted from logs, metrics, transcripts,
  prompts, and errors. Authentication, schema, oversize, and unknown-action failures reveal no
  caller or domain data. Context source bytes remain available only in the authorized
  `read_context_link` result, preserving R15's disclosure boundary (INV §8/§13/§14).

  R18–R19 remain blocked by FS-17.R20; internal MCP keeps its shipped security contract until the
  narrow direct transport is reviewed and proven.

- **R20 — The approval exemption widens no boundary it did not already sit
  inside.** Exempting Chuck's own actions from the human approval gate (FS-03.R40) changes who
  is asked, never what is permitted. Every exempt call still crosses the same loopback-only `/mcp`
  route behind the existing `localOnly` wrapper, still carries the per-agent token minted for that
  agent's current generation, and is still authorized server-side against that agent's own identity
  before it does anything — an exempted call that fails authorization fails exactly as it does
  today. The exemption grants no filesystem path, no command execution, and no network reach,
  because none of the exempt actions has any. It is not a security control being removed: the
  approval prompt was never the thing authorizing these calls, and INV §14's rule that a loopback
  bind is not a browser or filesystem boundary is the reason the server-side authorization exists
  and is unchanged. Provider- and user-configured MCP servers gain nothing from this requirement;
  their tools keep the gate.

- **R21 — Serving a file's contents is a new boundary with its own stated
  policy.** No shipped route returns the contents of a caller-named file: R15 keeps that closed for
  folder selection, R13 forbids it for project resources, R16 refuses a filesystem path as authority
  for a context read, and R6 makes path policy boundary-specific. FS-03.R55's viewer therefore
  inherits nothing and needs its own policy, which is this. The only readable root is the working
  directory recorded on that agent's own session snapshot, read from server-side state; the request
  supplies a path and can never supply or influence a root. That path is cleaned and refused before
  any filesystem access when it escapes the root, cannot be expressed inside it, or names `.git`;
  the one exception is an absolute path whose leading components spell the recorded directory in
  another case, where that case-variant of the directory alone is stat'ed to confirm it is the same
  directory, so the verdict still reveals nothing about the requested target or anything else.
  The candidate is then classified through an `os.Root` handle on that directory and opened through
  the same handle: `Root.Stat` decides the target's kind before anything is opened, and `Root.Open`
  returns the descriptor. Every resolution is root-confined, so a symlink inside the directory
  cannot lead out of it on either call. Classifying first is required rather than incidental —
  opening a non-regular target is what varies by platform and can block, so a socket must not depend
  on the open's verdict and a FIFO must never be opened at all. The window this opens between the
  two calls is closed by the post-open guard: size, modification time, kind, and content are all
  read from the returned descriptor, so a replacement after the kind check cannot redirect the read
  or serve a non-regular target. `os.Root` is the authoritative containment for content reads;
  TS-03.R24's `withinRoot` resolve-and-recheck remains a listing filter over path names that never
  returns bytes, and is not a second spelling of this boundary (`INV §2`). Only a regular file is
  accepted, the read is bounded by an explicit byte
  limit rather than by the file's size, and non-UTF-8 content is refused rather than transcoded or
  escaped. A file the root resolves but refuses to open — an unreadable mode or owner inside the
  working directory — is refused as unreadable, not as outside the directory; the outside-the-
  directory refusal is reserved for the path's form and the root's own escape verdict, so a
  person is never misdirected to a containment problem that does not exist (`INV §8`). The
  route is registered inside `routes()` so it sits behind `localOnly` like every other route
  (R2, `INV §14`); loopback is not authentication (R3), which is precisely why the root comes from
  session state instead of the request. Chuck's own home tree stays out of reach unless a
  session working directory is itself inside it, and R13's project-resources rule is untouched
  because this feature never makes that directory a readable root. Files Git ignores **are**
  readable inside the root: a deliberate product decision (FS-03.R55) that accepts a linked `.env`
  inside the working directory would display, on the grounds that the supervised agent already had
  that reach and a person is the one activating the link. R11 applies — traversal, absolute-path
  escape, symlink escape, target replacement between the kind check and the open, `.git`, socket,
  FIFO, unreadable-but-contained file, oversized, and non-UTF-8 each need an adversarial test. The
  socket and FIFO tests must run on the development platform rather than skipping: the socket
  fixture needs a path short enough for `sun_path`, and the FIFO open needs a bounded wait so a
  restored open-then-classify order fails instead of hanging the suite (`INV §17`).

- **R24 (shipped 2026-09-30) — File viewing intentionally trusts any local caller with the process's file
  authority.** This supersedes R21's readable-root policy when FS-03.R64 ships. The path supplied to
  the existing loopback file route is authority: after relative-path resolution against the
  session working directory, the server may read any regular file its OS identity can read,
  including a path outside every project, inside `.git`, or reached through a symlink. Absolute
  paths need no available working directory, and the route does not prove that a path came from a
  transcript or require a per-read confirmation. This is an explicit same-machine trust decision:
  another local process able to call Chuck can use the route as a direct reader for the
  Chuck user's text files, including secrets. OS permissions are the only filesystem
  authorization for an absolute target.

  The widened authority changes none of the content-safety or network boundaries. The response is
  still bounded UTF-8 JSON for a verified regular descriptor, never caller-typed file bytes.
  FS-03.R52 image previews carry only attachment-validated raster bytes as base64 inside that JSON,
  under TS-03.R40's image size/pixel bounds. Other binary files remain refused. SVG remains source
  text, and no unvalidated image bytes or active document content render inline.
  Directories and special files are refused without a content read, and no listing, browsing,
  writing, execution, durable access history, or automatic agent-visible content is added. The
  whole loopback mux remains behind `localOnly`, so R2 still rejects DNS-rebinding Host values and
  cross-origin browser requests, while TS-13.R5's separately authenticated tailnet chain keeps the
  file route in `remoteDenied`. Adversarial coverage proves absolute and relative resolution,
  symlink and `.git` admission, missing-workspace behavior, non-regular refusal without blocking,
  post-open descriptor classification, bounded/UTF-8 reads, local Host/Origin rejection, and remote
  denial independently (INV §14/§17).

- **R22 (shipped 2026-09-13) — Run work authority is bounded by durable membership.** On the existing
  per-launch token/identity boundary, only the standing run orchestrator assigned the current
  authoritative stage task may list/read and
  perform valid repair/cancel operations on tasks in that run. A normal task assignee may inspect
  and manage descendants of its own task; stable creator authority continues for its own work.
  These scopes are server-derived from immutable lineage and the current stage assignment, not a
  caller-supplied run/project/role. Superseded orchestrators lose current-stage authority atomically;
  creator rights cannot revive work in a closed stage/run. Task controls never allow child agents
  to report for an ancestor or mutate the stage cursor. Reads/arms/targets remain in the existing
  project boundary, and unknown/unauthorized ids share one error. Opaque execution handles guard
  staleness but are not credentials. This specializes R17's creator-only control for run-owned work;
  it does not create project-wide or cross-project access.
  Run membership grants access to bounded task reports and their deliberately supplied outputs,
  not arbitrary agent transcripts, filesystem paths, or every context reference another participant
  can read. Stage/replacement task attachments retain only the prior stage assignment's explicit
  references through normal work-derived membership; unrelated grants are never copied. Context
  reads still re-authorize through the context service, and deleted sources remain tombstones.
  A dedicated stage coordinator is an ordinary child assignee with its delegated subtree scope,
  including explicitly bound successor work under TS-10.R37; stage membership alone grants no
  run-wide authority. Coordinator bindings are server-derived and revision-checked. A successor
  inherits only the preceding coordinator's delegated scope and supplied context, not all work
  created by the same agent in other stages. Standing interventions do not change this boundary.
  FS-14.R78's material intervention mail is deliberately supplied same-scope data; source
  references remain subject to ordinary context checks, not blanket access to private conversations.
- **R23 — Paired phones on the person's tailnet are the one remote exception.** When
  remote control is on (FS-20), a second listener exists only inside the embedded Tailscale node
  (TS-13.R2) and serves only TS-13.R5's allowlist to devices that pass TS-13.R4's guard and R7's
  node-bound device credential. R1's loopback bind, R2's `localOnly` guard, and R3's same-machine
  trust keep governing the desktop interface unchanged; the two chains never share middleware.
  Nothing is published to the public internet. A remote request never widens permission policy
  (TS-13.R6), and device management, pairing issuance, and every configuration route stay
  loopback-only.

**R25** — Room MCP access requires recorded membership and the caller's generation-bound
identity; contribution additionally requires the current attempt/floor and authorized disposition.
Room ids, cursors, tokens and claimed actor ids never confer another member's authority. Human
room routes retain R1–R3 and stay outside the remote allowlist. TS-14.R10's shared public projector
keeps credentials and incidental private coordination payloads out of durable and live room
activity. Shared content has no system-instruction authority. Retained file origins reuse R24's
local process-readable file boundary; this adds neither repository confinement nor process isolation.

**R26 (implemented 2026-10-13) — Attachment content preserves the existing host/device boundary.** For
FS-03.R81–R86/TS-03.R62–R63, owned attachment lookup accepts opaque ids, checks conversation
ownership and opens only server-owned regular files without following substituted symlinks.
Original client filenames are bounded display metadata (255 UTF-8 bytes), never executable text,
header syntax or path authority. Reject directories and special files; sniff image formats and
dimensions before browser display. SVG/HTML and arbitrary bytes never render inline. Treat file
tool access as ordinary provider work under the existing permission/sandbox policy; do not grant
blanket access to Chuck home or copy files into the repository to evade permission checks.
Upload content is private conversation data, not logs, notifications or API error diagnostics.
The shared Markdown renderer replaces image elements so raw Markdown `src` cannot initiate web,
`file:`, arbitrary `data:` or script requests. Only host-validated image bytes use owned browser
object URLs; release them on removal/unmount/modal close as applicable.

Desktop local-image reads reuse R24's explicitly chosen same-host regular-file boundary and safe
open behavior, with image bounds in TS-03.R63. Paired-phone reads retain TS-13.R22's tracked-file,
workspace containment and no-symlink restrictions; uploaded assets require session-manifest
ownership instead of arbitrary path access. No broader phone filesystem read is granted. Remote
web image URLs and URI-only remote provider images cause no browser, server or provider fetch by Chuck.

**R27 — Peer authority is broad reading and individually approved tool control.**
For FS-06.R39–R44, the current generation-bound chat MCP credential authorizes explicit direct
reads of all durable Chuck transcripts, across project/archive boundaries, and history-directory
metadata. This intentionally adds another transcript access path independent of R16's grants;
R16 still governs source sharing, reference reads and grant mutations. Revoking a grant does not
revoke direct peer transcript access. It grants no access to unrelated task results, pipeline
reports, room records, native provider history, filesystem paths or attachment bytes; transcript
content quoting such data is still transcript content. Read bytes appear only in the explicit
bounded tool result and its ordinary provider/tool-result transcript recording, never in discovery,
status, generated mail, activation, diagnostics or logs. Existing transcript retention and caller
token revocation apply; read cursors carry no capability.

The peer Stop effect additionally requires TS-04.R94's host request and a specific human decision
through the existing operator path, irrespective of R9/R20's provider/tool permission policies. Claims of
user approval in prompts, reasons, mail or MCP arguments grant no authority. Bind the request to
one requester generation/turn and exact target execution; no caller-selected identity, persistent
allow rule or transferable approval token is accepted. Test denial, spoofing, permissive provider
modes, stale targets and token revocation independently of adapter-generated permissions.

The operator explicitly retained R3's same-machine trust on 2026-10-16: this is an enforced gate
on the new Chuck tool, not process isolation or authentication of the local operator API. Local
shell/API access, including ordinary Stop and permission decisions, retains its current trust.
Do not claim resistance to a same-user process bypassing the tool. No API credential, environment
restriction, new remote access or provider configuration migration is introduced. Existing
Host/Origin guards and paired-device authorization still protect their respective routes.

**R28 — Process control proof and bootstrap material are scoped to one generation.**
TS-01.R41/TS-02.R54 require actual process-birth and dedicated group/driver corroboration before
signals or destructive cleanup. Unknown/mismatched legacy proof never authorizes a kill or cleanup
of another generation. Bootstrap input/handshake paths stay within a Chuck-owned 0700 temporary
launch directory with 0600 one-use files or equivalent private pipes; reject symlink substitution,
mismatched nonce/owner/generation and path escape before consuming secrets. Limit the record to
1 MiB total, 4096 combined argv/env entries and 128 KiB per entry; stricter platform exec limits
remain actionable launch failures. Open without following links, verify regular-file ownership
and mode, atomically consume once and reject nonce replay before exec.
Only the bootstrap path appears in external-driver command text; environment/nonce/token values
do not. Remove artifacts on success, failure and cancelled launch through the same generation owner.

Native configuration-source consent is not authentication consent. TS-07.R19 retains existing
personal-auth and private-session-home ownership; selected setup roots cannot silently replace
them. No new source credentials enter snapshots, manifests or driver IDs.

**R29 — Local file editing grants bounded explicit write authority.** For
FS-03.R111–R112 and TS-03.R81, same-machine API callers behind `localOnly` may replace existing
complete UTF-8 regular files owned by Chuck's OS user and writable under their existing mode/ACL,
including outside all projects. The parent must permit creating/replacing the entry. This is a
deliberate extension of R24's read-only trust decision, not proof that a path originated in a
transcript. No remote device, room participant MCP tool or ordinary agent API gains a write route;
PUT routes are explicitly remote-denied, and Host/Origin rejection precedes every file operation.

Refuse final-component symlinks, multiple hard links, special files, non-owned files, missing
targets and targets whose mode/ownership/group/ACL/xattrs cannot be preserved by replacement.
Resolve ancestor aliases to a canonical parent, pin and validate that directory, and use
descriptor-relative no-follow final-entry operations where supported; never retarget a save by
following a newly substituted final symlink. Bind/recheck parent and target identity, permissions,
link count and metadata through commit. Unsupported safe-open/metadata behavior fails closed
rather than degrading into truncate or lossy replacement. Inode and modification/change times
necessarily change on successful replacement; access metadata must not. Reads retain R24's
broader symlink-following policy; read success does not imply Edit is allowed. Browser draft
content stays in the local browser site data under TS-08.R155, is not synced to Chuck's database
or transcript, and is not included in logs. Adversarial evidence covers symlink substitution,
parent replacement, hard links, ACL/xattr preservation/refusal, mode denial, FIFO/socket rejection,
local Host/Origin rejection and direct phone PUT denial independently. Noncooperating external
writers can race the final check/rename as explicitly accepted in TS-03.R81; do not claim OS-level
exclusive file ownership or protection against a hostile same-user process.

**R30 — Project file operations use a descriptor-scoped shared root.** For FS-11.R11–R16
and TS-03.R93/R94, read the configured project by validated id and derive its root only through
`ProjectResourcesPath` (TS-02.R13). Validate the resource parent and project directory as real,
owner-only directories. Open them and walk beneath them descriptor-relatively with no-follow
directory opens on every component, sharing the existing workspace no-follow open pattern in
`attachments.go`. A final symlink may contribute display metadata from its own directory entry.
Never resolve or disclose its target. Reject absolute paths, traversal segments, and non-regular
preview targets, and verify the opened descriptor before decoding content. Refuse an unsafe root
or unsupported safe-open platform. The existing general-purpose session and room file loaders
have a different trust scope and must never serve as fallbacks. Keep resource names and paths out
of access diagnostics, telemetry, SSE and transcript payloads. Register project browser read and
reveal endpoints behind `localOnly` and explicitly deny them to the remote mux. The paired
conversation readers also use this same descriptor-scoped opener under TS-13.R22. Tests exercise root,
ancestor and final-entry symlink substitutions, missing projects, path escapes, non-regular files,
and local Host/Origin and paired-phone denial (INV §14/§17).

**R31 — Finder reveals only an explicitly selected regular file.** Require a local menu
selection to call TS-03.R94 from the browser. The server resolves chat paths using the existing
local chat authority and working-directory rules (R24) and project paths using R30. Check the
target as a readable regular file independently of whether its content has a supported preview.
On macOS invoke the native reveal command with a fixed executable, separate arguments and a
bounded timeout. Use no shell, no content execution and no automatic retry. For project files
verify that the canonical path still resolves under R30 to the same descriptor identity just
before handoff. Finder consumes a pathname and may observe a subsequent rename by another
same-user process. The action neither reads nor executes the file at that point. Verify command
arguments and refusal paths with an injected runner, and actual selection with a local Mac check.

**R32 (planned) — Think Tank supervision (FS-21.R67–R73).** Narrow R25's
membership requirement to the existing turn tools. Authenticated coordination agents
may inspect and supervise any room and inspect all portable templates, including
instructions, across projects under TS-14.R34–R40. Keep automatic delivery scoped.
Never return staged replies, hidden openings, turn credentials or provider secrets
through structured launch data. Enforce actor generation and same-room input and
allowance rules at admission. Preserve human-only approval semantics and the local/remote
boundary. R24 allows the desktop reader to open arbitrary readable files including
secrets. R20's exempt tools must not inherit that authority. Return recorded file
references for ordinary provider-gated access and accept caller-supplied attachment
bytes, never a path for the host to open. No new file-write, browser-launch or permission
grant follows from room authority.

## 3. Interfaces & data shapes

Security-relevant interfaces are the single listener, Host/Origin middleware, launch token
registries, config/file-store mode helpers, federation approved-root sets, and backend env composer.
Their concrete payloads are owned by TS-03, TS-04, and TS-07.

## 4. Invariants

- **INV §11:** permission/config failure does not degrade into permissive behavior.
- **INV §12:** no spoofable identity crosses hook/MCP/process boundaries.
- **INV §13:** secrets never cross redaction or logging boundaries.
- **INV §14:** loopback binding plus browser Host/Origin validation is mandatory on every route.
- **R11 — Security-sensitive changes require adversarial tests.** Bind/origin/token/path/mode/redaction
  changes include negative regression coverage and cite the relevant requirement.
- **R12** — The release installer, on macOS and Ubuntu (TS-06.R42), has an explicit, limited delivery trust model.
  Before unpacking or activating a release it verifies the archive's SHA-256 against the matching
  GitHub Release manifest, stages it outside the selected runtime, and preserves the prior runtime on
  any verification or extraction failure. It never collects, copies, logs, or transmits provider
  credentials; guided sign-in delegates directly to the bundled provider path in an attached terminal.
  MVP artifacts are intentionally unsigned and unnotarized: checksums detect corruption but do not
  independently authenticate a compromised release account or manifest. Documentation must state that
  limit and the possible Gatekeeper approval; the installer must not bypass Gatekeeper, disable system
  protections, or request elevated privileges. The application-runtime root is separate from
  `CHUCK_HOME`, owner-writable only, and never used as authority for user config, sessions, or
  credentials (FS-10.R3–R9; TS-06.R13–R21).
- **INV §11:** an unusable project-resources path fails project creation or lifecycle composition;
  it never degrades into an agent launch without the promised accessible directory.

## 5. Deviations & open decisions

- R26 was approved 2026-10-12 and implemented 2026-10-13. Security tests cover opaque-id
  conversation ownership, symlink/special-file rejection, sniffed media types and bounded explicit
  local-image reads; the Markdown renderer and image-viewer tests confirm remote URLs are inert and
  only validated bytes reach owned browser object URLs. Existing desktop same-host and paired-phone
  tracked-workspace boundaries are retained.

- Same-machine API callers are trusted as described by R3; real API authentication is not shipped.
- Full environment inheritance is accepted behavior under R8. The UI masks likely secret fields but
  plaintext values remain in owner-only config and child environments; Chuck is not a vault.
- Provider credential checks remain heuristic for some CLI versions/storage layouts. A passed check
  is readiness evidence, not a security guarantee or entitlement check.
- Existing descendant modes are not recursively repaired and valid-name role/project symlinks are
  not rejected. These are explicit backlog hardening items, not shipped guarantees.

## 6. Traceability

- Network/browser boundary: `internal/server/bind.go`, `security.go`, `routes.go`.
- Tokens/identity: `internal/state/manager.go`, `internal/messaging/messaging.go`,
  `internal/server/messaging_registration.go`.
- Modes/path validation: `internal/config/atomic.go`, `validate.go`, `internal/configsource`.
- Project-resource containment: `internal/config` project-resource helper and
  `internal/server` project/lifecycle composers.
- Env/redaction: `internal/server/launch.go`, `internal/runtime/chat.go`,
  `internal/configsource/security.go`.
- Folder selection (R15): `internal/server/directory_picker.go` — the fixed `/usr/bin/osascript`
  path, the sentinel failures that keep script output out of responses and logs, and
  `TestDirectoryPickerRejectsNonLocalHost` / `TestDirectoryPickerFailuresAreSafeAndOpaque`.
- Context authorization (R16): token-derived identity in `internal/messaging`, centralized
  authorization/rendering in `internal/contextref`, and adversarial coverage named by FS-15.A2/A5–A7.
- Regression anchors: `TestDNSRebindingHostRejected`, `TestCrossOriginRequestRejected`,
  `TestHomeTreeIsOwnerOnly`, `TestPathTraversalRejected`, federation redaction/symlink tests.
