# TS-04 — Integration protocols

**Status:** Partial
**Code:** `internal/runtime`, `internal/hooks`, `internal/messaging`, `internal/server`, `internal/backend`, `internal/contextref`, `internal/cli`
**Absorbed:** exact source mapping in the [phase archive manifest](../../archive/phases/README.md)

## 1. Scope

This spec owns protocol boundaries between Chuck and agent CLIs: Agent Client Protocol (ACP),
lifecycle hooks, Model Context Protocol (MCP) messaging and context tools, terminal PTY/WebSocket
framing, and external CLI compatibility policy. TS-11 owns the planned provider-native skill views
and direct-path prompt fallback; those add no MCP tool or protocol schema.

## 2. Design & constraints

**R1 — Chat uses ACP over child stdio.** The adapter is launched as a process group. Chuck
performs ACP initialize, starts or loads a session, sends prompts, maps streamed updates to normalized
events, and terminates the whole group on stop/failure. JSON-RPC ids are correlated and malformed or
unknown notifications cannot crash the runtime.

**R2 — ACP is normalized before product code consumes it.** Provider-specific content becomes the
internal event vocabulary (`assistant_text`, tool call/update, permission request/resolution,
turn/error boundaries). Persistence, SSE, indexing, and UI consume normalized events, not raw ACP.

**R3 — Session start/load omit inherited model fields.** When federation says the provider-native
model is authoritative, Chuck omits the ACP model key. An explicit user/model override is sent.
Provider identifiers are adapter-owned; silently substituting a different model is a compatibility
deviation that must remain visible.

**R4 — Permissions are a single-winner protocol.** A permission request remains pending until one
approve/deny/cancel/timeout path atomically claims it. Exactly one ACP response and one normalized
resolution are emitted. Unknown/already-resolved decisions return a conflict.

**R5 — Hooks are authenticated HTTP producers.** Each launch receives a random scoped token and
loopback hook URL. Hook POSTs include token, agent identity, event type, and safe payload. The server
validates token→agent binding before updating status/tracking; hook scripts never write SQLite.

**R6 — Messaging is one in-process MCP authority.** `/mcp` exposes `list_agents`, `send_message`,
and `check_messages` from the Go process. Each chat launch receives a scoped registration/token.
No second MCP process owns state. Transport is loopback streamable HTTP.

**R7 — MCP identity is server-derived.** Tool callers cannot choose their sender id. The token maps
to the live agent; recipient resolution follows FS-06. Registration creation and teardown are
generation-scoped so an old runtime cannot delete a new runtime's identity. Revoking a launch's
token also closes the MCP transport sessions opened with that token, so a client that exits
without MCP DELETE leaves no retained session; other launches' sessions are unaffected.

**R8 — Terminal uses a driver seam.** xterm owns a server-side PTY and WebSocket bridge; tmux owns a
reattachable session; iTerm2 is an optional macOS driver. Terminal input is raw bytes, while a JSON
text frame with `cols`/`rows` requests resize. Viewer disconnect never stops the runtime.

**R9 — External CLI capabilities fail honestly.** Missing binaries, rejected flags, failed
initialize, unavailable credentials, and unsupported interface/backend combinations return bounded,
backend-specific errors. Chuck does not claim a capability solely because a binary exists.
A session setting the provider refuses reports only the JSON-RPC message, except that a recognized
Claude `claude_code_version_too_old` rejection names the selected Claude Code version, the required
version, and R76's source-specific repair (update that Claude Code, or for an explicit bundle choose
Installed/update Chuck); no other provider error data is returned.

**R10 — retired 2026-08-14:** Startup bounds and diagnostics shipped as R22; optional-integration
flag fallback/probing remains planned as R23.

**R11 `(planned)` — Real-provider compatibility gates are recorded.** Claude/Codex MCP registration,
Codex chat resume, Claude terminal flags/hooks, and OpenCode launch flows require pinned,
credentialed acceptance before a release claims those combinations.

**R13 — Claude chat uses the official adapter boundary.** The `claude-acp` backend
executes the pinned `claude-agent-acp` package entry point and speaks ACP protocol version 1. The
adapter owns its compatible native Claude executable; Chuck passes provider configuration only
through documented ACP session metadata and uses the adapter's `--cli` delegation for credential
checks. Interactive terminal launch and hook settings remain a direct-Claude-CLI path.

**R14 — Prompt delivery is adapter-specific and fail-closed.** Claude receives the composed prompt
through its documented ACP metadata. `codex-acp` does not consume an ACP `systemPrompt` or prompt
metadata field; Chuck instead merges the composed start prompt into the adapter's documented
`CODEX_CONFIG` JSON object as `developer_instructions` before spawning it. That overlay value
replaces Codex's native one, so the merge runs inside the profile-refresh lock, after the refresh
and immediately before process start, and prepends the overlay's existing value or, when absent,
the native value resolved by `configsource.CodexDeveloperInstructions` from the child's
`CODEX_HOME` in the Codex resolver's layer order (user, active profile, launch project; codex-acp
trusts every session root). An empty composed prompt leaves the environment unchanged. A
malformed overlay or native config, or a conflicting non-string value, is a launch error, not a
best-effort prompt omission. The generic ACP shape omits `systemPrompt` for Codex.

**R15 — Native-auth readiness is a fixed-command probe, not a dashboard login flow.**
One provider-metadata helper owns the CLI `chuck auth` login argv and each non-interactive
readiness probe. The onboarding UI supplies only static provider guidance and reuses the ordinary
backend save/check (TS-03.R15); the server never starts or proxies a login command. Each probe uses
an explicit allowlisted executable and argv through `exec.CommandContext` (never a shell), a bounded
deadline, inherited provider environment, and sanitized bounded diagnostics. Claude retains its
adapter-delegated `auth status` probe and no-color compatibility retry; when the executable rejects
the probe argv itself, the bounded result is `skipped`/`cli_incompatible`, not a credential failure
(INV §12). Codex first asks the pinned
private Codex CLI for `login status`; a successful native result is sufficient, otherwise a
configured `OPENAI_API_KEY` is checked through the existing models endpoint. Raw status output,
account identity, and credential values never cross the process/log/API boundary.
Claude requires native status content in addition to process exit. It accepts the pinned adapter's
validated `loggedIn` JSON status, including its API-key and external-provider distinction, or
recognized legacy status text. Readiness requires a successful exit whose output states the
sign-in. Help or diagnostics that mention it are unavailable. Capture is capped at the
writer and an oversized reply is unavailable. Unknown or empty successful output is unavailable; Claude reports
`skipped`/`status_check_unavailable`, while Codex retains its configured API-key fallback.
Without a key, a Codex that rejects the status command reports `skipped`/`cli_incompatible`.
Antigravity uses the documented sign-in exit codes only after detecting the standalone status
command (R130).

**R17 — Pipeline tools extend the one scoped MCP authority.** The existing `/mcp`
server adds `report_pipeline_stage_result`, `propose_pipeline_template`, and
`propose_pipeline_run`; there is no `start_pipeline_run` tool. All derive caller identity from the
per-launch token and return bounded structured results. Reporting delegates to TS-09's atomic
current-attempt service. Proposal tools are limited to token-bound Chucky-role chat sessions,
call the canonical pipeline validator, and commit their bounded canonical proposal record before
returning data/digests: they cannot save, start, or approve. Tool registration, token generation,
teardown, transport, and redaction remain the existing R6–R7 authority rather than a second MCP
server.

**R18 — Effort delivery is adapter-declared and fail-closed.** The three shipped
providers accept effort through three structurally different mechanisms, so the adapter declares
*which* mechanism it uses and the runtime performs it; the runtime never branches on backend type
inline (the rule `internal/backend/adapter.go` already states for argv, env, and resume):

- **Model-suffix** (`codex-acp` chat) — **retired by R47: the pinned adapter parses no
  model from the session request at all, so this mechanism delivered nothing.** Retained here for
  citation resolution; R47 is the live rule. The adapter encodes effort into the ACP model identifier
  as `model[effort]`, the shape its pinned adapter parses. Because the model id is built in two places,
  the suffix is composed by one `LaunchSpec` accessor consumed by **both** `sessionNewParams` and
  `sessionLoadParams`; INV §2 names this exact pair as having twice drifted on `model`, so effort
  must not become the third occurrence. An omitted effort yields the bare model id unchanged, so a
  catalog that declares no levels produces byte-identical parameters to today.
- **Post-session config** (`claude-acp` chat) — the adapter accepts effort only as a session
  configuration option after `session/new`/`session/load` returns, and Chuck will not write the
  user's native Claude settings files to seed it earlier (TS-07.R4). The runtime therefore issues the
  option call as part of its own launch sequence, **before** the runtime is registered or announced,
  and returns an error on failure so the caller's existing generation-scoped
  `teardownAgentRegistration` is the single cleanup path (INV §4). No prompt is sent in that window.
- **Argv flag** (`claude-acp` terminal) — the interactive Claude executable takes the level as a
  launch flag, composed with the existing hook-settings args.
- **None** (`opencode-acp`, `antigravity-acp`) — no mechanism exists, so these adapters declare no
  effort delivery and FS-09.R39 rejects a declared level at save time rather than at launch.

Resume and switch re-apply effort through the same mechanism as launch. For the post-session
mechanism this is mandatory rather than incidental: the adapter re-reads its own settings default
when a session is loaded, so an unapplied effort silently reverts a resumed agent to a level nobody
chose — INV §1's "state derived from the old side must be explicitly republished" at a lifecycle
boundary.

**R45 — Fast-mode delivery is adapter-declared, capability-gated, and
fail-open.** Fast mode reuses R18's shape — the adapter declares the mechanism, the runtime performs
it, and no code branches on backend type inline — but has exactly one mechanism and the opposite
failure posture:

- **Post-session config** (`claude-acp` chat, `codex-acp` chat) — both pinned adapters accept fast
  mode only as a session configuration option after `session/new`/`session/load` returns. The
  adapters use **different option identifiers** (`fast` and `fast-mode`), so the identifier is
  adapter-declared exactly as R18 declares the effort option id, and never spelled at a call site.
- **None** (`claude-acp` terminal, `opencode-acp`, `antigravity-acp`) — the interactive Claude
  executable exposes no fast-mode launch flag and the other two adapters expose no mechanism at all,
  so these declare no fast-mode delivery and FS-09.R50/R52 reject a declaration at save time and a
  request at launch, rather than at the provider.

Three constraints separate this from effort. **The value shape is the adapter's, not
Chuck's:** Chuck advertises no `session.configOptions.boolean` client capability, so both
pinned adapters degrade to their two-value select and accept the strings `on`/`off`. The runtime
sends that spelling and does not send a JSON boolean, which the pinned Claude adapter would accept
and the pinned Codex adapter would too — but only the string form is guaranteed by the advertised
option, and INV §12 makes the advertised form the one to use. **Application is gated on the live
advertisement, not the catalog:** both adapters return the session's available configuration options
from session creation and resume, and surface fast mode only when the session's current model
supports it. The runtime sends the option only when that list contains the adapter's declared
identifier. This is not defensive padding — it removes a real adapter disagreement rather than
encoding it, because the pinned Claude adapter throws `Unknown config option` for an unadvertised id
while the pinned Codex adapter accepts the call and silently ignores it, so an ungated call would
mean two different things per provider. **Failure is open, not closed:** unlike R18's post-session
effort call, a fast-mode option that is absent, rejected, or fails does **not** fail the launch
(FS-09.R55). The runtime records the applied fast mode as off and continues, because an unavailable
speed boost leaves the agent cheaper and slower rather than running at a setting nobody chose. R19's
never-retry-bare rule therefore does not apply: there is nothing to retry, the conservative
resolution *is* the fallback.

Every fast-mode application — session start (launch, resume, switch) and the live toggle — logs the
value Chuck sent (`on`, `off` or `none`) beside the adapter's readback of the option: `on`, `off`,
`unreported` when the option carries no value, `unrecognized` for any other value (never logged
verbatim), or `unadvertised`. A rejected or contradicted application logs at warning level with its
error. Each turn whose session offers or was sent fast mode logs the same pair with its agent,
generation and turn identifiers when the prompt is sent. The readback is adapter configuration
evidence under R54, never the tier the provider served; Chuck records no served tier without a
provider receipt (INV §22).

Resume and switch re-apply fast mode through the same mechanism and the same shared helper as
launch, for R18's reason and INV §1: the adapter re-derives its own fast-mode default when a session
is loaded, so an unapplied fast mode silently reverts a resumed agent. Because the option must be
read from both the `session/new` and the `session/load` result, the decode and the apply are each
one helper consumed by both paths — INV §2 names that exact pair as having twice drifted on `model`
and once been at risk on effort.

**R46 — The session configuration option list is decoded in `acpmap.go`
like every other ACP shape.** `session/new` and `session/load` return a `configOptions` array that
Chuck currently discards. Reading it introduces a new ACP wire shape, and TS-01's isolation rule
keeps every ACP shape decode in `internal/runtime/acpmap.go` so an adapter version bump has one blast
radius. The decode yields a normalized "which option identifiers does this session advertise" answer
for the runtime; it does not leak the ACP option structs, their `type`/`category`/`options`
vocabulary, or their provider display copy past that boundary. Provider descriptions in particular
are not surfaced to people: the pinned adapters disagree about whether fast mode's description names
its usage cost, so FS-03.R45 requires Chuck's own wording and INV §8 requires user-facing text be
in-vocabulary rather than passed through from an external tool. An absent, null, or unparseable
`configOptions` is treated as advertising nothing, which fails open to normal speed under R45 rather
than failing the session (INV §7).

The decode also retains each option's reported **`currentValue`**, and the option list is re-read
from **every** response that carries one — including `session/set_config_option`, whose response
schema requires the rebuilt full set — replacing the previous list rather than merging into it. Both
are load-bearing, and both were confirmed by driving the pinned adapters rather than by reading their
sources. Setting a model **changes which options exist**: against the pinned Claude adapter, setting
the model to one with no reasoning levels removes the `effort` and `fast` options outright, and a
subsequent call for either is refused with `Unknown config option`. A runtime that kept the
pre-model list would send exactly that refused call. And a peer may answer success while its own
rebuilt list reports a different effective value, which is the silent ignore BR-1 shipped, so
`currentValue` — not the RPC envelope — decides whether a setting Chuck required was honored
(INV §12, INV §17). A value the peer does not report is treated as unreported rather than as a
mismatch, so an adapter that legitimately omits it does not fail an otherwise good launch (INV §7).
One Claude model exception: the pinned Claude adapter answers a full model id it does not list
(`claude-opus-5-5`) with the listed alias row that resolves to it (`opus`), refuses values it cannot
resolve, and never crosses model versions; a listed reported row therefore honors an unlisted Claude
model request, while a listed request reported as another row stays ignored (confirmed live
2026-10-05 against claude-agent-acp 0.75.1 over Claude Code 2.1.282).
The readback is adapter configuration evidence and nothing more: it says the adapter accepted and
recorded the setting, not that the provider executed at it, and R54 forbids citing it as an
effective-model or effective-effort oracle.

**R47 — One ordered post-session configuration step replaces
model-suffix effort delivery.** R18's model-suffix mechanism is retired for `codex-acp`, and with it
the `LaunchSpec` accessor that composed `model[effort]` for both `sessionNewParams` and
`sessionLoadParams`. **The mechanism never worked.** The pinned ACP `NewSessionRequest` schema
declares only `cwd`, `additionalDirectories`, `mcpServers`, and `_meta` — there is no `model` field —
and the pinned `codex-acp` reads none, deriving the session's model and reasoning effort from its own
thread-start response. A live check against the pinned adapter confirmed a session requesting one
model at one level came up on the local Codex default instead, and that both values applied cleanly
as configuration options afterwards. So Chuck was sending an out-of-schema parameter into a void;
`claude-acp` also receives its model through `_meta`, the extensibility channel the protocol defines
and its adapter documents and reads, but a successful `session/load` restores the transcript's prior
model after reading that metadata. It therefore needs the same post-session application to make a
same-backend model switch effective.

Model, effort, and fast mode therefore reach a chat session through one shared helper that applies
them **in that order** after `session/new` or `session/load` returns, consumed by launch, resume, and
switch alike. Ordering is a correctness constraint the adapter imposes: applying a model resets the
session's effort to that model's supported-or-default level and recomputes its fast capability, so an
effort or fast mode applied first is silently discarded. Each setting is sent only when the decoded
advertisement (R46) contains the adapter's declared identifier for it, and identifiers stay
adapter-declared because all three differ per adapter — `codex-acp` uses `model`, `reasoning_effort`,
and `fast-mode`; `claude-acp` uses `model`, `effort`, and `fast`.

The three keep their own failure postures inside the shared step, and the helper must not flatten
them: effort stays fail-closed under R19 and FS-09.R40, model failure fails the launch for the same
reason, and fast mode stays fail-open under R45. `claude-acp` keeps `_meta` model delivery and also
applies and verifies the advertised model option after new or load. `opencode-acp` keeps
today's parameter unchanged, because
whether its pinned adapter reads it is unverified and changing delivery on an unverified adapter
would trade a known-good path for an assumption — INV §12's rule, and the same rule that makes this
requirement cite a live check rather than a code reading alone. "Unchanged" is not "working": it
still sends an out-of-schema top-level `systemPrompt`, and its model depends on an out-of-schema
top-level `model`. R54 records those members as unverified delivery paths and FS-09.A6 gates the
claim until the CLI is installed and checked at the effective provider.
Until verified, OpenCode advertises neither model replacement on native load nor history
primer delivery. Switches requiring those capabilities fail before the old runtime is stopped;
ordinary native restoration of the same identity remains supported (FS-01.R14–R15).

Because effort now applies to a live session as well as at startup, the same helper serves the
running-agent change in FS-03.R47 with no second spelling of the call (INV §2).

A refused setting reports bounded repair text under R12: the option, the requested value, the
backend and the `session/set_config_option` stage. Only the recognized provider-version and
model-policy shapes add provider detail. Any other peer message or data reaches one correlated
diagnostic naming agent, backend, start or live path, option, RPC code and data key names. A start
whose setting never answers names the backend and stage; only a live change offers Stop and Resume.

**R48 — Chuck holds a queued prompt itself; no adapter queue is
used.** Both pinned chat adapters process ordinary prompts as strictly sequential turns. Their
advertised steering extension is a separate operation, not an ordinary-prompt queue, so the
strongest portable Send promise is "runs as the next turn" (FS-03.R48) and the holding mechanism is
free to be Chuck's. It is, for three reasons that are properties of the adapters rather than
preference:

- **The native queues disagree, and one is destructive.** The historical
  `claude-agent-acp` 0.59.0 implementation keeps a FIFO
  `turnQueue`, pushing each prompt to the SDK immediately and echoing it back in submission order.
  Historical `codex-acp` 1.1.2 does the opposite: `prompt()` clears the session's current turn id
  and overwrites the single per-session active prompt, so the displaced one fails its stop check and
  its turn is interrupted. Static inspection of the current 0.75.1/1.10.0 pins confirms that Claude
  retains `turnQueue` and Codex retains one active prompt per session with supersession checks.
  Pushing a second ordinary prompt to Codex would kill the turn the person is waiting on.
- **A pushed prompt cannot be withdrawn.** The Claude adapter's orphan/zombie result accounting
  exists precisely because a cancelled queued turn's message has already reached the SDK. Holding
  host-side keeps withdrawal (FS-03.R48) a local state change instead of an accounting problem.
- **One behavior beats four.** Holding above the adapter gives `opencode-acp` the
  same behavior without checking whether its pinned adapter queues, superseded, or reject — the
  INV §12 posture that BR-1 exists because Chuck did not take.

The historical `codex-acp` 1.1.2 adapter wired neither Codex app-server `turn/steer` nor
`thread/queue`. The current 1.10.0 adapter exposes steering through R49's capability-gated ACP
extension, but still provides no portable, withdrawable ordinary-prompt queue; steering is a
stronger product promise than R48's hold, not a drop-in replacement for it.

**R49 — Steering is the `_session/steering` extension, gated on its
advertised capability, never on a version number.** Both current adapters implement the same agreed
ACP steering extension: request method `_session/steering`, advertised at handshake as
`initialize` response `_meta.steering.supported`. Chuck detects it from that advertisement and
from nothing else — not the adapter version, not the backend type — because the advertisement is the
contract the adapters themselves publish, and inferring provider capability from anything weaker is
the BR-1 failure mode. An adapter that does not advertise it exposes no Steer control (FS-03.R50);
queueing (R48) stays available everywhere and is unaffected.

The adapter owns the active-turn injection and Chuck must not reimplement it. The
currently pinned adapters also have a legacy idle path: when no turn is steerable — the turn ended
between the client's decision and the call — they start a detached new turn and return which path
they took. That path is the known lifecycle deviation; the planned host-owned replacement is
TS-04.R51. A refusal — content the current model cannot accept — is surfaced, not downgraded to a
queue.

**Version evidence, stated rather than assumed:** the retired 0.59.0 Claude and 1.1.2 Codex pins
predated this extension. The current 0.75.1 and 1.10.0 pins both advertise and implement it, so
steering is reachable once Chuck implements this planned requirement. Capability advertisement,
not those version numbers, remains the runtime gate; an adapter without the advertisement degrades
to "no Steer control" rather than breaking Send.

**R19 — A provider-rejected effort fails the launch; it is never retried bare.**
A pinned CLI may reject a level Chuck's catalog declares (hand-declared Claude levels, an older
CLI, a provider that withdrew a level). INV §12's usual detect-and-retry-without-the-optional-flag
pattern is deliberately **not** applied here: retrying without effort would start an agent at a
different level than the person chose, which FS-09.R42 forbids. The rejection instead surfaces as a
bounded, backend-specific launch error naming the effort field, and the process group is terminated.
Raw provider output stays behind the bounded vocabulary per R12.

**R20 — Codex gets an isolated runtime profile.** Chuck launches the `codex-acp`
child with `CODEX_HOME` set to `<chuck-home>/codex`, a `0700` directory under the owner-only
Chuck home, so Codex writes its rollouts and native session index there instead of the user's
personal store (FS-09.R43). The value is composed once as a reserved, final child-environment layer:
it overrides ambient, backend, and model `CODEX_HOME` values in launch, resume, switch, and rollback.
INV §2 already names these paths as "the same thing built in parallel," and a resume that opened a
different home would abandon the session. Chuck's own process `CODEX_HOME` is left untouched, so
the federation resolver (`config_sources.go`) and model autosync (`codexmodels.go`) keep reading the
user's real home (FS-09.R44). Model and prompt still flow through ACP and the `CODEX_CONFIG` overlay
(R14); only the Codex child receives the isolated profile.

**R21 — The isolated profile is refreshed, never symlinked; honoring is credential-gated.**
Before each `codex-acp` child starts, one shared, serialized helper provisions its dedicated home and
one-way refreshes the provider-recognized personal setup from `${CODEX_HOME:-~/.codex}`: regular
configuration/authentication files and the skills, agents, rules, plugins, and MCP setup assets are
copied into the private profile. The helper tracks its managed destination paths so a source removal
removes only the corresponding private copy; it never deletes Codex-owned private state. It never
creates a symlink to the source, follows a source link outside the canonical personal root, or writes
into/mutates the user's real home. Session/history data, including its indexes, is excluded from the
refresh and belongs solely to the private profile; the selected top-level setup names are an explicit
allowlist, so new or unknown runtime-state files are not copied. A missing source setup asset is a
non-fatal skip; an unsafe or uncopyable selected asset fails the process start before spawn. The
profile destination must be a real directory and a canonical source/destination overlap is rejected
before mutation. Regular setup copies are owner-only while retaining a source owner-execute bit for
executable setup assets. The helper stages all selected entries and its managed-path manifest before
publication, and holds its serial guard through child process creation so every new child receives a
completed refresh. The startup context cancels waiting for the profile guard and is checked during
staging, before publishing the manifest and before creating the child. Cancellation observed
before manifest publication restores any already replaced entries. A completed refresh remains
available if cancellation prevents the subsequent child start. Existing children share this
profile and may observe a selected setup entry being replaced during a later refresh; publication
does not promise a snapshot-atomic view to those running children. A staging or publication error
retains the previous profile and manifest. The assumptions that the
packaged `codex-acp` honors `CODEX_HOME` for its rollout store, recognizes the refreshed setup, and
resumes against a non-default home are external-CLI compatibility gates (INV §12) confirmed by
credentialed acceptance before a release claims isolation, extending R11. Fake-ACP tests assert the
composed environment and profile-refresh contract only.

**R22 — ACP startup is bounded and reports safe stage-specific failures.** Each `initialize`,
`session/load`, and `session/new` call, and each call of the ordered R47 configuration step before
the runtime opens for turns, has a 30-second deadline bounded further by the caller's context. An
adapter exit, timeout or refusal of `initialize`, `session/load` or `session/new` terminates the
process group and returns the backend plus failed stage. The peer's message and data from such a
refusal are never returned; one correlated diagnostic records the agent, backend, stage, RPC code
and the data's key names. A configuration-step failure is reported under R47 and, for Antigravity,
R116. Claude maps recognized captured stderr to a small recovery vocabulary
(resource exhaustion, nested launch, authentication, or runtime incompatibility); unrecognized
stderr is never returned over the API and falls back to adapter/authentication verification
guidance. On Codex initialize, a broken or closed stdin pipe and stdout EOF both
use captured stderr to distinguish an explicit rejection of the `app-server`
subcommand from a generic adapter exit. Only the explicit rejection returns a
typed incompatibility with CLI update guidance. Launch and resume share this
boundary. `TestCodexAppServerStartupFailureRequiresExplicitEvidence` exercises
both transport failures with and without explicit evidence.

**R50 — Provider history replayed during `session/load` never becomes a Chuck event.** ACP
permits an adapter to restore native context by emitting `session/update` notifications while
`session/load` is in flight; the pinned Codex adapter does this. Those frames describe the
conversation Chuck already recorded, so the resume path holds a replay gate from the moment the
notification callback is installed until the `session/load` call returns, and no `session/update`
mapped to a normalized transcript event crosses the boundary while it is held: no sequence is
allocated, nothing is appended to the durable transcript, nothing is published to subscribers or the
global sink, and no replayed turn boundary drives agent status. Without the gate an open chat
re-renders and auto-follows its whole history as fresh live activity on wake, breaking FS-03.R3 and
FS-03.R35 (INV §1, INV §11). The gate covers only Chuck's view — the provider keeps its restored
context and answers the wake prompt with it. Replace-only live session state decoded from the same
notification (R24 available commands, R25 context usage) is not a transcript event and is accepted
during load as normal. `session/new` replays nothing, so the launch path holds no gate. The number of
suppressed frames is logged once per resume, because a provider that replays is otherwise invisible
in Chuck's own records.

**R51 — Idle steering returns control to the host.** The active-turn
`_session/steering` path returns `injected`, and its completion stays attached to the outstanding
`session/prompt`. If the adapter receives steering when no turn is active, it returns
`promptRequired` and guarantees that it did not enqueue, inject, or otherwise consume the supplied
content; Chuck resubmits that exact content through `session/prompt`. `startedNewTurn` is a
legacy detached-turn outcome and is not a safe retry signal or a completion owner for Chuck.
Claude 0.85.1 provides the request opt-in directly. The private release applies the version-locked
`codex-acp-2.1.1-steering-prompt-required.patch` after its clean install and records that patched
component as `2.1.1+chuck.1` (R79); patch drift fails release assembly, and assembly also refuses an
upstream source that already reads `idleBehavior`, so a no-longer-required patch is re-reviewed
rather than stacked (R61). The steering advertisement
still controls whether Steer is shown.

**R23 `(planned)` — Optional-integration version tolerance is probed.** An adapter flag or metadata
extension known to vary by pinned CLI version will use an explicit capability probe or a documented
unsupported-option retry only when dropping it cannot change the user's requested runtime behavior.

**R24 — ACP available commands are replace-only live session state.** The ACP decode
boundary recognizes `available_commands_update` and validates its standard `availableCommands`
items (`name`, `description`, optional unstructured `input.hint`). Each valid notification atomically
replaces, rather than merges into, the owning chat runtime's command snapshot; an empty update clears
it. The snapshot retains at most 256 entries; names are capped at 256 runes and descriptions/input
hints at 2,000 runes at decode/storage so provider output cannot create an unbounded user-facing
payload (INV §8). Invalid entries are skipped without losing
the other valid entries or disrupting the ACP stream (INV §7). This state is not a normalized
transcript event: it receives no transcript sequence, durable append, index entry, or global SSE
publication. A fresh launch/resume/switch owns a fresh snapshot, and stop/crash removes it with the
live runtime state (INV §1/§4).

The runtime/registry exposes a read-only snapshot method for TS-03.R24 and the TS-03.R95
composer projection. The snapshot preserves the provider's list without independent command
discovery or taxonomy inference. ACP advertises
names without the invocation slash, so UI selection inserts `/<name>` as ordinary prompt text; a
Codex skill name beginning `$` becomes `/$<skill>`. Pinned evidence: Claude adapter 0.59.0 sends the
snapshot after new/load/resume and on `commands_changed`; Codex adapter 1.1.2 sends built-ins plus
cwd/additional-directory-discovered `$` skills. Those versions are historical evidence; static
inspection confirms that the current Claude 0.75.1 and Codex 1.10.0 pins retain the same
`available_commands_update` behavior. The ACP v1 command contract and current pinned adapter
implementations are the compatibility authority, not provider-specific parsing in Chuck.

Codex ACP 2.13.0 `parseCommand` reads a command only from a prompt's first text block. With Claude
adapter 0.115.1, a command after other blocks ran, but the rest of that prompt got no reply
(disposable probes, 2026-12-21). Person input whose trimmed text is `/` immediately followed by a
snapshot name, case-insensitively, alone or before any whitespace, is therefore written as the whole
first text block of its own `session/prompt`. Input queued for a waiting assignment is
written as that prompt immediately before the unchanged continuation prompt in the same turn; the
continuation follows only after an `end_turn` result with no session failure, accepted Cancel or
stop, and its outcome then no longer decides the command's receipt or quota source. Inline peer mail
is not appended to such a prompt and stays pending (COMPACT-WAIT-1).

**R25 — ACP context usage follows the adapter's context channel.** The pinned Claude adapter's
`session/prompt` result `usage` object is token accounting
(`inputTokens`, `outputTokens`, `cachedReadTokens`, `cachedWriteTokens`, `totalTokens`) and does not
declare a context window, so it does not set `context_pct`. Its `session/update`
`{sessionUpdate:"usage_update",used,size}` notification is decoded at the ACP boundary and replaces
the owning live chat runtime's context percentage with `used / size`; invalid negative usage or a
non-positive size is ignored, and a value above one is capped at one. Each accepted notification also
republishes the value immediately through the existing status write+touch seam — the current status
row's `context_pct` alone, leaving its state, detail, trace, and `busy_since` untouched, because a
`usage_update` implies no status transition — so a long turn's meter does not hold a stale percentage
until the next tool/status event (FS-02.R26, INV §1). An unreadable status row is skipped rather than
replaced with an empty one; the next status write carries the value forward. The current value is
still carried into the terminal turn status and rollup, preserving the existing dashboard and resume
contracts.
The fake ACP adapter emits these same shapes so protocol tests do not assert an invented wire
contract (INV §11).

**R26 — Messaging addresses and wakes stopped wakeable agents through one helper.**
Recipient resolution and `list_agents` draw from a single shared addressable-set query: running
chat agents plus stopped chat agents passing FS-01.R33's wake gates (pipeline attempt history is
not a gate, FS-14.R74). "Single" is
literal — **one** statement over **one** SQLite snapshot, with each row carrying its own
availability. Reading the two halves as two statements let a Stop landing between them return the
agent as running and again as stopped-wakeable, duplicating it in `list_agents` and making
`role@project` resolution report a false ambiguity (INV §1/§5). The two queries also share one SQL
spelling of the wake gates so single-agent candidacy and the directory cannot drift (INV §2). Every
`list_agents` entry gains the additive `availability` field (`"running"` | `"stopped_wakeable"`,
FS-06.R22); existing fields, including `state`, are unchanged. Mail insertion stays durable-first
exactly as today (INV §15).

**Superseded 2026-08-22:** the per-agent cooldown/in-flight wake-candidacy map and the
`delivered_via` `wake_attempted`/`wake_failed` claim protocol formerly specified here are removed —
neither is live code. Explicit mail activation (FS-06.R24–R27) durably claims the opportunity
instead, and TS-04.R27 describes how a claimed activation reaches the provider. The addressable-set
contract above this notice is unaffected and still ships.

**R27 — Provider activation is a deliberate prompt bridge, not a control
notification.** The pinned ACP v1 surface and packaged adapters expose no portable notification that
wakes an idle model or initiates tool use. Historical `claude-agent-acp` 0.59.0 and
`codex-acp` 1.1.2 evidence established `session/prompt` as the inference entrypoint; static
inspection confirms the current 0.75.1 and 1.10.0 pins retain that entrypoint and no semantic wake
capability. Steering is not a wake primitive. ACP `mcp/message` is an unstable transport wrapper,
not a semantic wake; the current pinned Codex adapter advertises ACP-MCP transport unsupported, and
ordinary MCP resource/list/progress notifications do not start a model turn. Chuck therefore
implements a claimed activation by one ordinary `session/prompt` carrying a short, code-owned,
kind-specific instruction. For `mail`, it says only that mail work is available and directs the
agent to the existing `check_messages` tool; no message body, subject, sender, transcript, artifact,
or context reference is embedded.

The runtime must durably run TS-01.R21's kind-owned pre-side-effect transition before writing that
prompt frame; for `mail`, this is FS-06's non-replayable attempted boundary. It emits no synthetic
user-authored normalized transcript event for the host instruction, while the provider may retain
the prompt in its own session context because an actual reasoning turn was requested. MCP remains
the pull surface for the payload. A future adapter-specific wake or ACP extension may replace this
bridge only through a separately capability-gated requirement; document notifications,
`session/resume`, MCP notifications, and unadvertised extension methods must not be repurposed as an
inferred wake contract. R27 replaces the unread/cooldown nudge mechanics superseded in R26;
FS-06.R24–R27 have shipped. Recipient discovery and the shared wakeability query remain unchanged.

**R28 — Pull-based context extends the existing scoped MCP
authority with tools, not prompt resources.** The one `/mcp` server adds five bounded tools whose
caller and launch generation come from the existing token session:

- `share_context(to, source, label?, description?)` accepts only
  `source:"current_turn"`, `source:"latest_completed_turn"`, or
  `source:"current_pipeline_report"`. For `current_turn`, the context service snapshots the caller's
  complete normalized turn events after the previous `turn_end` through the highest complete
  transcript sequence visible at the call. The caller emits its reasoning-relevant conclusion
  before this call; content emitted later is outside the immutable span. `latest_completed_turn`
  resolves the exact range ending at the most recent `turn_end` and is available only during a later
  turn started for some independent reason—context sharing does not create that turn. Session
  metadata and switch markers before the chosen turn are not included, and such a marker also
  closes any turn left open on its far side: a stop or crash that never wrote `turn_end` cannot
  extend into the turn that follows the resume. For
  `current_pipeline_report`, the service joins the caller plus token generation to the current
  pipeline attempt and requires its immutable report to be accepted. The call must occur after
  `report_pipeline_stage_result` succeeds but before the reporting turn's `turn_end`; once pipeline
  reconciliation advances or completes the run, this friendly selector returns
  `source_unavailable` and creates nothing. Each selector is
  canonicalized to an exact R2 locator before the transaction creates a grant. `to` uses TS-01.R22's
  context-specific durable chat-agent directory, not mail addressability; success creates only the
  reference/direct grant and emits no message-insert signal or wake. The result returns
  `context_ref_id`, `grant_id`, and the resolved source descriptor.
- `list_context_links(include_hidden?, limit?, cursor?)` returns only active direct grants to the
  caller, newest first. Each item contains bounded grant presentation/provenance and intrinsic source
  metadata plus its personal hidden state; it contains no source body and no future work attachment.
  Hidden grants are excluded unless `include_hidden` is true. Default limit is 20 and the accepted
  range is 1..50.
- `read_context_link(context_ref_id, cursor?)` rechecks the token-derived caller's effective
  authorization on every page and returns at most 32 KiB of deterministic UTF-8 text, the intrinsic
  source descriptor, `complete`, and an opaque `next_cursor` when content remains. Transcript
  rendering consumes TS-01.R22's shared semantic event projection, folds assistant deltas, and
  represents normalized prompts, tool activity/results, diffs, errors, annotations, and turn
  boundaries as bounded plain text; an unknown normalized event gets an explicit bounded marker.
  Pipeline rendering includes only the accepted outcome, summary, details, checks, and declared
  outputs. A field returned by the transcript/report authority is chunked through the same cursor
  rather than copied whole or silently omitted. If the tolerant transcript reader skips a physical
  record above its 8 MiB safety limit, its new diagnostic becomes a bounded
  `[Chuck omitted an oversized transcript record]` marker at that stream position, including
  when the skipped record is the selected turn's first or last record; a record skipped outside the
  selected turn is not marked. A supplied cursor must name a rune boundary inside the fixed source:
  an offset that splits a rune or reaches past the end returns `invalid_cursor` rather than
  replacement text or a false `complete`. Reading has no personal-state side effect.
- `set_context_link_visibility(grant_id, hidden)` lets only the grant recipient hide or unhide its
  personal direct-share projection. It changes no grant authorization.
- `revoke_context_grant(grant_id)` lets only that grant's grantor revoke it. It changes no reference,
  source, or other relationship.

All tools return bounded structured JSON using stable outcomes including `context_not_found`,
`context_source_unavailable`, `source_unavailable`, `recipient_not_found`,
`ambiguous_recipient`, `invalid_cursor`, `context_busy`, and `validation`; unauthorized and unknown reference/grant
reads both use `context_not_found`. `source_unavailable` means a share-time friendly selector has no
eligible current source and no row was created; `context_source_unavailable` means an authorized,
already-canonical reference now points to a deleted or unreadable source tombstone. Label is capped
at 200 runes, description at 1,000 runes, and cursor/list/page bounds live in one context limits
module shared by MCP, service, rendering, and tests. These calls do not consume the FS-06 mail
budget. Each `share_context` selector resolution and `read_context_link` transcript render is one
full transcript scan that checks request cancellation on every record. At most four such reference
scans run server-wide, in a pool separate from R93's eight peer scans; excess calls are refused with
`context_busy` (transient under FS-17.R3), creating or reading nothing, instead of queuing.

The initial implementation does not register MCP resources/templates or return ACP
`Resource`/`ResourceLink` prompt blocks. The pinned adapters lower ACP resource blocks into
model-visible prompt material, and portable provider use of MCP `resources/list`/`resources/read`
has not passed the real-provider compatibility gate. A later resource template may delegate to the
same token authorization and read service; it cannot become a second context authority or expose a
global resource list.

- **R29** — The existing `/mcp` server adds `create_task`, `get_assigned_task`,
  `report_task_result`, and `cancel_task`. All derive caller identity, task ownership, and assignment
  from the per-launch token under R6–R7, return bounded structured JSON with stable outcome codes, and
  take cursor and size bounds from the shared limits module, as R17 and R28 established for the
  pipeline and context tools. There is deliberately no task-graph query or listing tool, because that
  would reintroduce the polling the feature exists to remove. Registration, token generation,
  teardown, transport, and redaction remain the R6–R7 authority; no second MCP server appears. See
  TS-10.

- **R30 — One classifier owns retry classification, not the tools.** A single table in
  `internal/messaging` maps every agent-facing refusal code to its FS-17.R2 class, and the shared
  refusal helper applies it. No handler classifies inline and no domain package carries a second
  map, because two classification sites drift and the drift is invisible to the caller. A refusal
  code with no table entry classifies `transient` (FS-17.R9) and fails a guard test that derives the
  code set from the emitting call sites rather than a hand-written list. Classification is a
  presentation of the refusal the tool already returned: it runs after the decision, reads no
  storage, starts no transaction, and cannot change an outcome code. See FS-17.

- **R31 — Structured content is emitted by the shared result helpers.** The existing
  `jsonResult` and `errResult` helpers in `internal/messaging` set
  `mcp.CallToolResult.StructuredContent` to the same value they marshal into the text content block,
  so no handler can emit one channel without the other and the two cannot disagree (FS-17.R7). The
  pinned `github.com/modelcontextprotocol/go-sdk/mcp` supports setting that field directly on the
  result; because every handler's typed output parameter is the empty interface, the SDK derives no
  output schema, so this adds no `outputSchema` to `tools/list` and changes no handler signature or
  input schema. Declaring output schemas later is additive and is deliberately deferred until the
  pinned Claude and Codex adapters' handling of them is verified (FS-17.A6). Values that cannot
  marshal to a JSON object omit the field rather than fail the call (FS-17.R12).

### Approval exemption for Chuck's own actions

- **R41 — One composed Chuck-tool identity, derived not duplicated.** The set
  of tool identities exempt from the approval gate (FS-03.R40) is composed once, at the same place
  that registers the in-process MCP server, from that server's registered name and its registered
  tool names — not from a second hand-maintained list that could drift as tools are added or renamed
  (INV §2, INV §10). Each identity is the canonical `mcp__<server>__<tool>` form the ACP adapters
  use. The set reaches the runtime as a launch parameter on the same overlay seam as the knowledge
  parameters (TS-01.R27), so launch, resume, switch, wake, and pipeline stage start all receive the
  current set through one helper and no agent carries a stale set from a frozen session snapshot.

- **R42 — Identification is an exact match on composed identity, and fails
  closed.** A pending `session/request_permission` is exempt only when the tool identity the adapter
  supplies matches a composed identity exactly, on both server name and tool name. The runtime reads
  that identity from the adapter-supplied tool name — `toolCall.title` for adapters that carry the
  raw name there, and `_meta` fields that carry it explicitly where present — and from nowhere else:
  not from `toolCall.kind`, not from `rawInput`, not from the reason text, and never from whether the
  agent belongs to a pipeline or a task. A request whose identity is absent, unparseable, or matches
  a tool of the same name on a **different** MCP server takes the ordinary gate. Evidence for the
  supplied shape, recorded because the design depends on it: historical
  `claude-agent-acp` 0.59.0 falls
  to the default branch of `toolInfoFromToolUse` for any non-built-in tool and sets `title` to the
  raw tool name (`dist/tools.js`), while historical `codex-acp` 1.1.2 builds the same
  `mcp__<server>__<tool>` form. Static inspection confirms the current 0.75.1 and 1.10.0 pins retain
  those identity shapes. Each supported backend's actual shape is confirmed under the credentialed
  gate before that backend is claimed (FS-09.A7, INV §12); an unconfirmed backend prompts rather
  than exempting.

- **R43 — The exemption answers with a single-use allow and creates no
  provider-side rule.** The exemption responds by selecting the adapter's single-use allow option,
  not its always-allow option, so the decision is Chuck's on every call and no persistent
  permission rule is written into a provider's configuration. The always-allow route was examined
  and rejected on evidence: `codex-acp` offers both "Allow for This Session" and "Allow and Don't Ask
  Again" under the identical ACP option kind `allow_always`, so a client choosing by kind cannot tell
  a session-scoped rule from a persisted one, and Chuck will not write a durable provider
  permission a person never chose. Single-winner resolution (R4) is unchanged: the exemption is one
  more path that atomically claims a request, and it emits exactly one ACP response and one
  normalized resolution like every other.

- **R44 — The approval deadline is optional and off by default.** The runtime's
  auto-deny timer is armed only when an explicit deadline is configured (FS-03.R43). With none, a
  gated request has no timer and remains pending until a decision, cancellation, or agent stop
  claims it under R4. Removing the timer removes a resolver, never a claimant: cancel, stop, and
  crash teardown already resolve pending requests and are unchanged. A pending request is process-
  lifetime state, as it is today; nothing about holding it longer makes it durable across a restart.

### Direct Chuck action transport

- **R32 (planned) — One typed action registry replaces the internal MCP authority.**
  `internal/messaging` retains one registration for each FS-17.R13 action identifier, its bounded
  description, typed input, and handler. The registry derives and resolves one JSON Schema from the
  handler's Go input type, decodes with unknown-field rejection, validates before invoking the
  handler, and returns one provider-neutral `{result,is_error}` value. The result/refusal helpers and
  retry classifier remain shared by every handler; no HTTP route, CLI command, domain package, or
  knowledge file owns a second action list, schema, result formatter, or retry table (INV §2).
  `github.com/google/jsonschema-go` becomes the direct schema dependency; the MCP SDK is removed.

- **R33 (planned) — Direct transport is blocked on the Codex sandbox gate.** No transport is
  selected while FS-17.R20 is unmet. A candidate must be narrowly scoped to the managed chat
  process, require the action credential from R35, bound and validate input before dispatch, and
  work in the exact packaged Codex/ACP runtime under its default sandbox. Broad shell network
  access, filesystem IPC, an unauthenticated route, and a provider-specific fallback are excluded.
  The transport contract returns to design review before implementation.

- **R34 (planned) — `chuck action` is the only agent client.** The packaged command
  `chuck action <action> --input -` reads exactly one JSON object from standard input and invokes
  the reviewed R33 transport with its credential supplied only through process environment. An action whose
  input type is empty may omit `--input -`; every other action rejects missing input. The command
  unwraps the private transport envelope, writes only its `result` object plus one newline to standard
  output, and exits zero exactly when `is_error` is false. A transport failure that has no server
  result is converted to one bounded FS-17-shaped refusal on standard output and a non-zero exit.
  Diagnostics go only to standard error. `chuck action describe <action>` projects R32's
  compiled description/schema locally as JSON without transport or authentication; neither command
  reads SQLite, calls a domain service directly, retries
  an action automatically, accepts a token argument, or falls back to an unauthenticated route.

- **R35 (planned) — Generation, hooks, and actions use independent identities.** Generation remains
  a non-secret lifecycle/attempt identifier safe to persist and project. Launch, resume, switch,
  wake, task, and pipeline composition mint separate random hook and action credentials; only the
  action credential is registered in memory with `{agent_id,generation}`. Hook handling retains its
  current credential, payload, and state validation; action lookup uses its own credential to
  recover caller and generation, then rechecks the authoritative running row and chat interface
  before dispatch. A hook payload cannot select an action and an action body cannot submit a hook
  event. Teardown removes the exact action registration on every stop, crash, failed
  start/resume/switch, and shutdown before a later generation becomes authoritative (INV §4/§5).

- **R36 (planned) — Action availability is a runtime-only overlay.** Every chat process receives
  reserved final-layer action client parameters defined by the reviewed R33 transport. The CLI path
  is the absolute executable of the dashboard version that launched the process and the action
  credential is R35's independent secret. One shared overlay helper adds them plus a short
  command-discovery prompt to fresh,
  resume, switch, wake, task, and pipeline chat composition. The overlay is structurally invisible
  to frozen session configuration and composes once with TS-11's optional knowledge overlay; terminal
  processes receive none of it. A chat launch fails before process start if the current executable
  cannot be resolved, because starting without the promised action client would strand autonomous
  mail, task, and pipeline work (INV §3/§6/§11).

- **R37 (planned) — Activation and assignment prompts name the direct action.** The mail activation
  bridge directs the agent to `$CHUCK_ACTION_CLI action check_messages`; the dependency bridge
  directs it to `get_assigned_task`; pipeline assignment/result-boundary text names
  `report_pipeline_stage_result`. They carry no action payload or credential. All source-fact,
  claim, attempt, quiescence, response-before-release, and commit-before-effect ordering remains
  owned by TS-01, TS-09, and TS-10; a shell process boundary is not treated as evidence that an
  action committed or a turn ended.

- **R38 (planned) — Provider MCP remains provider-owned.** Removing `/mcp`, the
  `chuck-messaging` registration, generated Chuck MCP configuration, and `LaunchSpec`'s
  internal MCP field does not filter, rename, copy, or reinterpret MCP servers discovered through
  Claude/Codex native configuration or another provider's own setup. The former reserved-name
  collision check is removed because Chuck no longer injects that name. Configuration federation
  continues to inventory provider MCP metadata under TS-07, and provider launch behavior remains
  native/provider-owned rather than flowing through R32.

- **R39 (planned) — Direct actions are one release-gated provider contract.** The completed build
  exposes no internal MCP fallback, selector, or provider branch. Pinned credentialed Claude, Codex,
  and OpenCode sessions must each invoke structured success and refusal results through
  R34 on fresh launch and resume before release; switch, mail wake, task activation, and pipeline
  reporting use the applicable provider combinations. Fake ACP proves composed parameters and action
  semantics but cannot satisfy this gate. If any supported chat adapter cannot execute the packaged
  client or consume its output, the migration does not ship rather than retaining MCP for that
  provider (INV §6/§12).

  This release gate is subordinate to FS-17.R20: implementation does not start until packaged Codex
  can reach the reviewed narrow transport under its default sandbox.

**R52 — retired 2026-10-03:** Legacy tmux adoption removed by R78's stopped-process cutover.
**R78** — Chuck's MCP implementation name is `chuck-messaging`, and `/mcp` and
`/api/hook` use `X-Chuck-Token`; hook scripts read `CHUCK_HOOK_TOKEN` from the `CHUCK_*` launch
environment (FS-10.R26). Keep one definition per header/env spelling and update every producer and
consumer together. Tool names remain unchanged; descriptions follow FS-18.R18. Reject the old
header, mint credentials on new launches as today, and use only `chuck-` for tmux creation/discovery.
Do not discover/adopt old-prefix sessions or add aliases. No seamless live transition from an old
install is promised; the operator's supervised cutover (FS-10.R25) is retired (INV §2, §10). Verify
new launch/hook/MCP wiring and the sole tmux prefix with focused fixtures.

**R53 — Waking/deferred mail shares the existing protocol and bounded prompt builder.** (shipped 2026-09-13)
Extend `send_message` with optional boolean `wake`, default true; reject non-booleans. Successful
results retain message identity and include the effective `wake` plus `delivery: queued_waking` or
`queued_deferred`; these describe scheduling intent, never guaranteed immediate execution. Expose
the same optional choice on existing user/API mail entrypoints, with their existing default waking
behavior, and include wake intent in mailbox results. Deferred recipient resolution uses existing
non-archived chat identities in active projects, preserving project/authentication/terminal refusals
while separating addressability from current wake eligibility. No new tool or provider method is
required. All send paths use the same state helper; ordinary best-effort FYIs use `wake: false`.

**R79 — The managed adapter baseline moves to Claude ACP 0.85.1 and Codex ACP 2.1.1.**
(shipped 2026-10-06; version pins and the Codex steering patch superseded 2026-12-09 by R119–R122)
This supersedes R61's version numbers; R61's patch rule carries forward. Claude uses
`@agentclientprotocol/claude-agent-acp` 0.85.1 over the Claude Agent SDK version that release
requires (0.3.286 or later); Codex uses `@agentclientprotocol/codex-acp` 2.1.1 with a direct
`@openai/codex` 0.159.3, the newest release inside the adapter's declared `^0.159.1` range (Codex
0.160.0 is outside it and is not bundled). Static inspection of 2.1.1 on 2026-10-05 found idle
steering still starts a detached turn and `parseSessionSteerParams` still drops `_meta`, so the
`promptRequired` patch is regenerated as `codex-acp-2.1.1-steering-prompt-required.patch` and
reported as `2.1.1+chuck.1`. Re-deriving the R62 surface from the 2.1.1 dist (2026-10-06) found
the shapes Chuck decodes unchanged: the AIR v1 keys `asyncTasks`/`agentFileChangeReport`, the
`async_task_*`, `subagent_*` and file-report request shapes, and the `asyncTasks.backgrounded`
tool-call marker. What changed is adapter-side: the AIR block is sent only to a client offering
`_meta.jetbrains.air` (Chuck does), `goal` moved under it, `diffStats` became `diffPatch`, and an AIR
client's command completions carry output in terminal `_meta` instead of `rawOutput` — Chuck reads
neither, so nothing is lost. 2.1.1's new opt-in AIR capabilities (`diffPatch`, `rawInputRendering`,
`planContentDelta`) stay unoffered under R62. The fake's advertisement is the reviewed 2.1.1 one.
Claude 0.85.1 keeps its MCP,
system-prompt, executable-resolution and steering request contracts unchanged (inspected
2026-10-05). Chuck does not adopt Codex's `_meta.mcpStartupAwaitTimeoutMs`, read-only access
preset, or either adapter's initialize-only ACP v2 surface in this baseline.

**R80 — Session notices are an opt-in, bounded update kind.** (shipped 2026-10-06) Initialize advertises
ACP's unstable `clientCapabilities.session.notices` capability using the exact key and shape of the
pinned adapters and the `@agentclientprotocol/sdk` schema Claude 0.85.1 pins (1.6.0; notices exist
since 1.5.0): a non-null object, `{}`. A `notice` `session/update` decodes to
`{severity, title, description?}` with the title capped at 256 runes and the description at 2,000
runes (INV §8), maps an unknown or absent severity to `info`, and becomes one durable transcript
event of a distinct `notice` kind replayed by the existing transcript paths (TS-02) and phone
projection (TS-13). It never changes agent state,
unread counts, notifications or search agent-text: it projects as metadata (`transcript.ProjectEvent`)
and the UI card preview skips it on both live and replay paths. An untitled notice is dropped with a
content-free warning; an undecodable frame is dropped like any other update. Withdrawing the capability restores the adapter's message-text fallback with no data
change, so the unstable ACP surface remains reversible.

**R81 — A steer-backgrounded tool joins the existing background-task contract.** (shipped
2026-10-06) When an advertised background-task runtime (R62 `asyncTasks`) moves an in-flight tool
call to the background — in response to Steer or otherwise — it announces the task with
`async_task_spawned.toolCallId` naming that call, which the existing R62 mapper already turns into
the FS-03.R59 background-task events. Both pinned adapters gate that announcement and the AIR
marker `_meta.jetbrains.air.asyncTasks.backgrounded: true` on `tool_call_update` behind the same
`asyncTasks` offer, so the marker carries no fact the task link lacks; Chuck does not decode it
separately. The tool call keeps its own events (Claude completes it with a "running in background"
result), and the shared UI projection derives its backgrounded state from the linked task
(TS-08.R86). No Chuck cancel is issued, and the steer outcome reported to the person is unchanged.
Without the advertisement, today's steer behavior and rendering stay exact. The fake's
`steer_backgrounds_tool` scenario reproduces the inspected 0.85.1 sequence.

**R82 — Provider model policy refusals keep the active runtime truthful.** (shipped 2026-10-06) Launch and
`session/set_config_option` model application treat an adapter error (including Claude's
`PreModelSwitch` hook block and allow/deny-list refusal) as a rejected switch, and after any model
application read the effective model from the returned or next live option list rather than the
request. A mismatch between requested and effective model is reported as a rejection, never stored
as the requested model, and never retried with another model. Claude 0.85.1 sends both refusals as
`-32603 Internal error` with the CLI text in `data.details`; `modelPolicyRefusal` recognizes only the
hook form (`blocked by a PreModelSwitch hook: <reason>`, reason whitespace-collapsed and capped at
300 runes) and the denied-value form (`Invalid value for config option model:`, reported without
the payload), and reports nothing else from the data (R12). A `session/new` veto succeeds on the
SDK default model, so Chuck's following model application is the call that carries the refusal.

**R83 — The internal MCP server uses go-sdk 1.8.0 without changing its protocol.**
Bump `github.com/modelcontextprotocol/go-sdk` to v1.8.0 for its session-leak, close-deadlock and
input-size fixes. The server keeps its current stateful streamable HTTP mode and negotiated MCP
revision; it does not enable stateless mode, serve MCP `2026-07-28`, declare `outputSchema` (R31's
deferral stands), or set any `MCPGODEBUG` compatibility flag. Existing token, origin and hook
checks must pass unchanged under the new SDK defaults. The SDK serves `2026-07-28` only in
stateless mode, so no version restriction is configured; `TestServerKeepsLegacyProtocolRevision`
guards the negotiated revision (shipped 2026-10-06).

One builder formats at most 15 whole messages and at most 64 KiB of serialized UTF-8 mail-section
content, including attribution and the overflow notice. Use existing 8,000-byte body/200-byte subject
limits and the effective combined per-turn budget (default 50), frozen for the active turn.
Also respect any smaller remaining prompt
allowance after the primary assignment/user input; never clip that objective to fit mail. Stop at
the first message that does not fit the selected class's ordered batch, retaining overflow. Queries
fetch at most 15 candidate rows; aggregate remaining counts in SQL rather than loading the inbox.
Mail-triggered turns select waking mail first, then deferred mail; each class uses created_at and
message_id ascending. Other turns select unread mail chronologically. Ensure a maximum-size valid
message fits an otherwise empty mail allowance; test encoding overhead. Mail activation base text
is short and supplies this allowance. Overflow alone never schedules a follow-up.

Each entry supplies message id, bounded sender identity/display attribution, timestamp, subject,
complete body, optional reply id and wake intent. Escape the structured envelope so peer text cannot
masquerade as Chuck metadata; label it peer input, not system authority. Bound display metadata
without clipping the message body/subject. Include remaining pending counts and say that
`check_messages` is available for deliberate overflow/history retrieval, without instructing a
mandatory fetch. Do not add message content to activation rows, status details or SSE notifications.
Keep the original user transcript text unchanged. The shared runtime applies TS-01.R31–R33 and
TS-02.R34 to all prompt paths; no provider-specific mailbox injection or acknowledgement is needed.

Contract tests exercise omitted/true/false/invalid wake through real serialization, all turn sources,
whole-message and encoded-size limits, waking priority, mailbox/manual-read races, turn budget
reset, cancellation/transport error/invalid-result recovery, and successful read projection. Fake
provider tests also fail batch preparation after the mail activation's attempted boundary and prove
that the activation stays retired while its messages stay recoverable. Fake
provider tests must inspect actual `session/prompt` content and prove no mandatory mailbox call or
deferred-only prompt. The existing packaged Claude/Codex continuation probes in TS-09.R47 also
verify one inline mail body without an acknowledgement tool; they remain implementation acceptance,
not a design blocker. Update operating-agent knowledge and tool descriptions with these semantics.

**R54 — A provider-contract claim needs an oracle Chuck does not author.**
(shipped 2026-09-13) BR-1 shipped a `model` member that the design asserted, the implementation
emitted, the fake accepted, and no provider ever read: every layer agreed because every layer was
derived from the same asserted shape. Three rules separate a contract statement from a restatement
of Chuck's own intent.

- **The pinned request schema is the oracle, enumerated separately from the builder.** The session
  request member set — `cwd`, `additionalDirectories`, `mcpServers`, `_meta`, plus `sessionId` on
  load (R47) — is transcribed from the protocol schema the pinned adapters decode with, and the
  check compares `sessionNewParams`/`sessionLoadParams` against it. A member outside that set is
  recorded per backend as an unverified delivery path, never as a working one, so adding one is a
  test failure rather than a silent no-op. Backend types are enumerated from the adapter registry
  (`backend.Types()`), so a new adapter must declare its position instead of inheriting silence
  (INV §2, INV §17).
- **The fake peer drops what the pinned peer drops.** `testdata/fakeacp` decodes `session/new` and
  `session/load` through that same member set before any test can observe the parameters. A double
  that echoes unknown members lets an integration test prove delivery the provider never performs,
  which is how FS-09.A15's fixture agreed with a broken path.
- **Provider *behavior* needs a reachability trace or a credentialed receipt.** A statement that a
  provider honors a value is supported either by a complete trace from the wire call to the
  provider-side read, or by a credentialed run that observed the effect. An adapter-local readback is
  neither: R46's `configOptions.model.currentValue` is **adapter configuration evidence** — it says
  the adapter accepted and recorded the setting — and is **not** provider execution evidence. A
  pinned adapter reported a stale `currentValue` alongside correctly requested models in its SDK
  init, assistant, and usage signals, so treating it as an execution oracle produced a false
  finding that would have added a redundant delivery path (INV §12, INV §17).

R55–R60 were unshipped Cursor backend requirements, retired with that design on 2026-09-23; the
IDs are not reused.

**R61 — The packaged Codex baseline is ACP 1.12.0 with its compatible Codex 0.154.0.**
(R79 superseded these version numbers on 2026-10-06.)
The bump consumes 1.11's paginated load/fork history and finalized standalone MCP-elicitation
permission completion plus 1.12's canonical tool names, elicitation-form fix and turn-diff-derived
file reports. Chuck neither consumes the adapter's recommended model/reasoning values nor
session-goal extension. Static inspection of 1.12.0 confirms that idle steering still starts a
detached turn and its request parser still drops `_meta.steering.idleBehavior`; the
`promptRequired` patch required by R51 is therefore rebased, source-hash locked and retained. It may
be removed only when an upstream advertised/request-level contract provides the same no-consumption
outcome and R51's compatibility receipt passes.

**R62 — Capability negotiation is bilateral and extension-scoped.** Initialize sends
the canonical ACP `clientCapabilities.subagents:{}` plus AIR v1 capability keys only for
`asyncTasks` and `agentFileChangeReport`; it does not advertise plan updates, goals, recommended
configuration, provider management or an elicitation UI Chuck does not implement. (Planned R118 offers form
elicitation only.) The decoder
accepts only known boolean/object shapes from `agentCapabilities.sessionCapabilities` and bounded
AIR metadata and maps them into TS-01.R35's value. Native subagents, fork, background updates,
targeted stop and file reports remain disabled independently when their matching advertisement is
absent. Capability/version/backend inference is forbidden (INV §11/§12).

**R63 — Thoughts and native child sessions share normalized event mapping.**
`agent_thought_chunk` maps to TS-01.R35's live-only reasoning notification; malformed, empty or
oversized chunks are dropped/bounded before fan-out. `plan` remains deliberately dropped. With
negotiated subagents, `subagent_spawned` creates a bounded activity scope before child output, every
later update is routed by its ACP child session id, and `subagent_state_update` closes that scope
under its immediate parent. Child text/tools/diffs/permissions reuse root mapping with activity
scope. The mapper replaces each child provider tool-call id with TS-01.R35's stable activity-scoped
id across call/update/result/diff/permission events and retains the reverse map only for the active
runtime generation. Within it, at most 256 live children are admitted; a completed, failed or
stopped child frees its slot and keeps an oldest-first tombstone for the last 64 ended children so
late frames keep their attribution, and a live child is never forgotten to make room. An ended
child's open reasoning span is released at its end; later reasoning opens a new span. A call's tool
name is retained only with its open input and is released at its result (INV §16). Child permission and elicitation requests still resolve through the root
transport and single-winner permission gate using that normalized id. Without bilateral
negotiation, the adapter's legacy ordinary tool call passes through unchanged. History orphans map
to the explicit durable `disconnected` state; unknown live child ids produce a bounded protocol
diagnostic and no invented Chuck identity.

**R64 — Background terminals are normalized async tasks, not Chuck tasks.** After
AIR async negotiation the runtime maps `async_task_spawned` and `async_task_state_update` into one
stable background-task lifecycle keyed by the root agent, optional child activity and adapter task
id; related tool-call id is retained and output is never copied. `_session/async_task/stop` receives
the agent's root ACP session id and the adapter's raw task id after a generation-scoped lookup, also
for a task announced under a child session: the pinned adapters keep one task registry per root
session and refuse a child session id. Task/process ids
never come from the browser unchecked. Acceptance of the request emits no optimistic terminal state.
Task maps are bounded to announced unfinished tasks plus a bounded terminal tail and are cleared on
generation teardown; load reconstruction de-duplicates the durable lifecycle before republishing
(INV §1/§5/§16).

**R65 — Native fork has one provider-independent wire operation.** The runtime sends
standard `session/fork` only after initialize advertises `sessionCapabilities.fork`, with the source
native session id and the same shared cwd/additional-directory/MCP builders used for session open.
It trusts only a non-empty returned target session id, applies the ordinary post-session config
verification, and exposes neither provider ids nor fork request members above `internal/runtime`.
Where the provider persists instructions in the conversation (Codex), fork sends no new
system-prompt overlay or primer because the provider conversation already contains the source
context. Claude sets its system prompt per process and keeps none in the conversation, so its fork
and the fork's load send exactly what the source's own resume would: the frozen persona, the source's bridge and
this process's runtime guidance (R101). Both carry the same startup inputs, so an adapter that
opens the fork inside `session/fork` reuses that query on load instead of starting another. Load/fork replay accepts every paginated chronological page, rejects cyclic or
unbounded cursor traversal, and de-duplicates updates before they reach the clone transcript. A
post-fork local failure invokes standard `session/delete` best-effort on the target before process
teardown; no native app-server method is called directly (INV §2/§12/§15).

**R66 — New metadata strengthens existing events without replacing them.** ACP 1.12's
top-level tool-call/update `name` is decoded into the existing normalized name and wins over the
title/kind fallback; conflicting later names cannot change the permission identity of an already
pending call. For each root prompt, Chuck requests at most one AIR v1 file-change report using a
generation/turn-derived request id, accepts one matching bounded `session_info_update`, validates
every absolute path against cwd/additional directories, and records its declared-incomplete and
uncertainty fields. The report supplements Files tracking only: it never fabricates file contents,
patches, line counts or completeness and never replaces ordinary ACP diffs. Duplicate, stale,
malformed, unavailable or unmatched reports are ignored with bounded diagnostics. The 1.11
standalone MCP elicitation fix is consumed through the existing permission lifecycle; Chuck adds
no provider-specific elicitation form.

**R67 — Recipient refusals derive from the addressable-set resolver alone.** When
`send_message` or `create_task` resolution against R26's addressable set returns not-found, the
tool returns the ordinary `recipient_not_found` outcome and wording. The refusal path performs no
pipeline-association lookup and no second resolution over the context-recipient set; the special
pipeline-stage wording is removed (FS-06.R37). Ambiguity, retry classification and the context
plane's resolver are unchanged.

**R68** — **ACP context usage preserves the raw pair it already reports.** The sole ACP
decode boundary normalizes an accepted `usage_update` into one value containing `used`, `size`, and
the capped `context_pct`: `used` must be non-negative, `size` positive, and values outside the host
integer range or a malformed/missing pair reject the entire update without disturbing the last-known
reading. `used > size` retains the reported integers while capping the percentage at one, matching
R25. The live runtime stores that normalized value and one renamed shared republish helper writes
percentage and optional raw pair together through the existing status write-and-touch seam, leaving
state, detail, trace, and `busy_since` untouched. Turn-end rollup, stop, resume, switch, and restart
use TS-02.R39's same tuple; no second percentage derivation or raw-count store is introduced
(INV §1/§2/§11/§16).

Prompt-result token accounting still cannot produce context usage because it declares no window.
A percentage-only hook report remains compatible and makes the raw pair unavailable for that newer
reading; a hook event with no context field preserves the tuple. Terminal and older producers gain
no inferred counts. The fake ACP adapter and mapping tests exercise the real `used`/`size` wire
shape, invalid pairs, zero, over-window usage, and mid-turn republish independently of the runtime
helper (FS-02.R62, TS-04.R25, INV §17).

**R69 — Claude chat adds Chuck instructions to the native coding preset.**
For FS-18.R17/A13, both `sessionNewParams` and `sessionLoadParams` build the Claude metadata
prompt through one small shared builder with this shape:

```json
{
  "_meta": {
    "systemPrompt": {
      "type": "preset",
      "preset": "claude_code",
      "append": "<LaunchSpec.StartSystemPrompt()>"
    }
  }
}
```

The existing cwd, MCP servers, model, additional directories, resume id and other Claude options
remain intact. An empty composed prompt still selects the native preset with an empty addition;
it never becomes an empty custom replacement. Do not introduce an undocumented top-level ACP
field, SDK wrapper, adapter patch, copied native prompt or new dependency version for this.

The pinned `@agentclientprotocol/claude-agent-acp` 0.75.1 starts from the `claude_code` preset,
replaces it for a string `_meta.systemPrompt`, and forwards object properties while fixing
`type`/`preset`. Its SDK accepts the preset's `append` and routes it to the native append-system-
prompt option. This source trace, together with the SDK's public system-prompt contract, establishes
the supported path; R54 still separates sent/accepted metadata from effective provider behavior.
Tests exercise the adapter-supported object shape for new and load independently of the builder,
and fail against the previous string form. Claude terminal keeps `--append-system-prompt`; Codex
chat keeps its existing `CODEX_CONFIG.developer_instructions` merge, preserving pre-existing
overlay instructions and unrelated keys. No native base-instruction replacement is introduced.

The change requests additive delivery on resume but leaves native prompt-snapshot policy alone.
A provider may retain its previously captured prompt until its own refresh boundary; do not clear
history, force compaction, disable snapshotting, or start a replacement session to hide that
limitation. Record effective fresh/resume evidence and the pinned-provider limitation under
FS-18.A13. A new conversation is the immediate-adoption path; role edits otherwise retain their
existing future-launch semantics. Permission policy, tool availability, authentication and user
configuration discovery are outside this correction.

**R70 — retired 2026-10-03:** Installed-only resolver replaced by backend-mode resolver R75.

**R71 — Every provider consumer shares selection and preserves profile ownership.**
Route all launch composers and process starts, including rollback/wake/task/pipeline/clone and
Claude terminal drivers, through R75. Resolve before irreversible launch side effects and before
stopping a live runtime for a switch; a later spawn race still returns a bounded start error.
Use the same selection for version checks and native login/readiness. `providerauth` continues
to own fixed argv: Claude `auth login`/`auth status`, Codex `login`/`login status`; neither native
command depends on finding a different `claude`/`codex` through the adapter PATH. Preserve the
existing status-flag fallback, Codex API-key alternative, and explicit login-command override as
an advanced login-only exception, never as executable discovery or a readiness bypass.

CLI auth target selection: an explicit backend must have the requested provider type; otherwise
choose the configured default backend if it has that type, else the sole matching backend, else
report ambiguity with `--backend` guidance. A selected backend uses its default model unless
`--model` names another existing model; invalid selections fail before spawn. A missing catalog
uses ambient selection only; a corrupt/unreadable existing catalog is an error, not a default.
Login and probes use the personal auth/config profile which feeds the existing Codex refresh,
not `<chuck-home>/codex`; R20–R21's session isolation, refresh source and no-write-through
guarantees do not change. Do not redefine personal-home ownership from backend `CODEX_HOME` in
this change: login/readiness must use the same process-owned personal source as refresh, overriding
scoped home values consistently with launch, rather than authenticating a profile launch will not use.

**R72 — Version observation is bounded and never a version-equality gate.**
On explicit Refresh provider, existing save/readiness actions or an actual process-start operation,
the selected executable may be asked for `--version` without a shell or model turn. Bound a version
probe to two seconds and 8 KiB combined captured output; share a two-probe concurrency limit and
the readiness operation's six-second total deadline. Capture at the writer boundary and terminate
timed-out children. Retain only parsed provider version and bounded status; never return raw
stdout/stderr, credentials or arbitrary provider detail. Unsupported output/exit/timeout is
unknown, not incompatible or a launch veto. A successful probe proves neither auth nor feature support.

GET projections only resolve/stat and reuse an observation for the same selection and executable
identity (including symlink target), at most 60 seconds old; otherwise omit the version/check time.
Keep at most the last observation per configured backend/model and discard on config change/removal;
publish a refresh observation only after R53 of TS-03 accepts its original catalog/selection under
the lock. A rejected refresh must not leak its observation into a concurrent GET's projection.
No persistent version registry, history migration or background updater/poller is added. Mark it
last checked, not the guaranteed version of a later spawn. Login/version/readiness errors use the
existing bounded failure vocabulary and no automatic prompt retry.

**R73 — Catalog freshness is independent of packaged executable versions.**
Remove `AGENTDECK_CODEX_VERSION` as runtime/catalog authority and the equality rejection in
`ReadCodexModelCatalog`; preserve schema validation, visible entries and add-only merge. Continue
reading the existing personal Codex home and Claude settings source; neither the private session
store nor adapter package metadata is a provider catalog. Existing autosync opt-in remains required.
The explicit refresh action reuses the per-backend import helper, locks the latest catalog for the
add-only merge and never writes a stale whole-document snapshot. Do not claim catalog completeness,
model entitlement or runtime support; configured exact selectors still reach provider validation.

**R74 — retired 2026-10-03:** Installed-only recovery replaced by source-aware R76.

**R75 — One resolver selects a backend's provider mode before its executable.**
Accept provider type, backend `provider_mode`, merged process/backend/model environment, original
user PATH and the running release's managed runtime root. Omitted mode is `installed`. In that
mode resolve `CLAUDE_CODE_EXECUTABLE`/`CODEX_PATH` with model > backend > process precedence; an
effective empty value requests discovery. Accept literal absolute paths or bare commands resolved
on the effective user PATH; reject relative paths containing separators with repair guidance.
Without an override, search absolute nonempty PATH entries then `~/.local/bin`, `/opt/homebrew/bin`,
`/usr/local/bin`, deduplicated. Exclude managed runtime directories and canonical symlink targets
from discovery; an explicit absolute user override remains deliberate configuration. Never invoke
a shell, source startup scripts, recursively scan or search application bundles.

In `bundled` mode select only the single provider executable identified by the running release's
verified layout/manifest; do not consult PATH or executable overrides. Return `source:bundled`.
Leave override configuration untouched; overwrite the provider's effective executable-override key
after all environment merging so no model/backend/ambient value can redirect the Bundle child.
Both modes invoke the same managed adapter/SDK/Node and use R71's
auth/profile rules; Claude terminal directly invokes the same selected provider. Never silently
fall through between modes. Missing managed artifacts, including source builds with no managed
release root, yield `bundled_provider_unavailable`; do not search previous release directories.

Return source, absolute launcher and bounded state; do not execute during resolution. Re-resolve
each start/refresh and preserve launcher/symlink paths rather than pinning their canonical target.
Canonicalization is only for validation/exclusion and observation freshness. All consumers share
this resolver, not separate installed/bundled lifecycle implementations. This supersedes provider
default ownership in R13/R15/R61, not ACP/SDK delivery or patches. OpenCode is unchanged.

**R76 — Recovery distinguishes selected source without replay or migration.**
Use the shared API envelope for `provider_executable_missing`, `provider_executable_invalid`,
`bundled_provider_unavailable` and `provider_incompatible`. Every provider error identifies its
effective source (including `bundled` for bundle errors). Include only safe provider/source,
desktop-only effective path, parsed version and evidenced required version. Apply FS-09.R77's
source-specific install/update/backend-Settings guidance, superseding R9's unconditional bundled
update copy. Recognized provider or native-session-format incompatibility and executable-selection
errors escape before resume/wake's new-session fallback; retain native id/transcript. Unknown
failures retain bounded diagnostics, never a guessed minimum/maximum version. Do not rewrite
native history, downgrade a session format, switch sources or replay prompts. Remote errors redact
paths and offer desktop Settings guidance, not new remote config authority.

**R77 — Provider-dependent feature checks stay at the existing integration boundary.**
For the exposed structured surfaces (model/effort/fast settings, steering, clone, native children,
background work and file reports), perform one implementation-time source audit of the current
adapter's underlying provider assumptions. Record only actionable dependencies in existing
capability tests/traceability, not a new compatibility registry. Prefer actual negotiated capability
or an existing bounded provider probe; an adapter's unconditional advertisement alone is not proof
for a variable CLI. Where no suitable probe exists, a narrow documented/tested version guard for
that specific feature is allowed; unknown then withholds only that unproven feature. Derive guards
from verified upstream contracts or observed failures and test them with focused fixtures, not
additional historical live-provider combinations. No speculative
global minimum, maximum-version cutoff or frontend semver branch is introduced.

Reuse existing runtime capability fields (e.g. `steering_available`) and backend-support projection;
invalidate/recompute on process/session changes. Retain existing unsupported/error UI conventions,
preserve refused drafts and never degrade safety-relevant settings or silently retry a side-effecting
action. A demonstrated essential protocol incompatibility fails launch; a demonstrated optional
dependency produces bounded unavailability guidance. Prefer updating the one managed adapter stack
to adding historical shims; do not fork an adapter per provider version, emulate missing features,
or add background compatibility discovery. TS-06.R31 bounds verification and expansion.

**R84** — Register `read_think_tank` and `submit_think_tank_turn` in the existing MCP
gateway with token-derived identity, shared FS-17 result/refusal helpers and registry-derived
approval exemptions. TS-14 §3 owns their shapes; no output schema, new ACP capability or provider
bump is required. The `think_tank` activation uses `StartActivation`'s guarded before callback.
Common normalized events/completion carry the captured executing turn id and source generation,
independent of held/Steer successor allocation. Finalization matches that immutable ownership and
seals it before successor frames. Room permission/child actions use a shared atomic source guard;
any runtime interface extension joins every implementation under INV §6. Existing private
Send/Steer semantics stay intact. The paused direct-transport migration is not a prerequisite.

**R85 — A live-process prompt failure is diagnosable without leaking provider data.** When a
`session/prompt` RPC fails while the provider process lives, the transcript error keeps the peer's
message plus only a recognized provider reason (R9/R82 vocabulary). One server log line correlates
the failure: agent, backend type, operation, RPC code, the provider data's top-level key names
(sorted, at most 8) and any recognized reason. Raw data values, prompt text and stderr are never
logged or returned (R12, INV §8). A successful RPC result that ends the turn on a terminal AIR
failure (R86) logs exactly one line instead (2026-10-26): agent, backend type, generation,
executing turn, operation and the failure's id, revision, category, severity and quota flag —
never its title/details text.

**R86 (implemented 2026-10-11) — Quota evidence is normalized at actual provider completion.** For
FS-01.R40–R45, add AIR `sessionFailure` to R62's bilateral capability negotiation and decode
`_meta.jetbrains.air.sessionFailure` from prompt results and `session_info_update`, retaining the
actual source generation/executing turn. The pinned Claude 0.85.1 and Codex 2.1.1 wire omits its
internal failure kind: their terminal `severity:"error"`, `category:"limit"`, empty `actions`
policy identifies account quota; `retry` identifies rate limiting and `new_session` identifies
session/context budgets. Validate the complete supported policy shape; missing/unknown evidence
is not quota. Warning/retrying updates never finish a turn. One shared settlement path covers
ordinary prompts and reserved activations, overriding a misleading `end_turn` to `error` for a
terminal quota failure and attaching bounded optional quota evidence to that `turn_end`.
Any other prompt result carrying a current `severity:"error"` failure (for example Codex's
`rate_limited` after exhausted 429 retries) is likewise a terminal provider failure (2026-10-26):
it emits one non-fatal transcript error with the bounded title/details, ends `error` without
quota evidence, settles unsuccessful (R88's needs-attention) and confirms no inline mail. Only
the prompt result is terminal; streaming warnings, retries and failures cleared by a result
without failure metadata remain recoverable, and cancellation keeps `cancelled`.
The same failure id/revision seen in an update and result yields one episode. Root ownership is
never inferred from child activity, current counters, arbitrary message text or an HTTP 429.

The managed Claude 0.85.1 adapter applies a version-locked `+chuck.1` repair: when a
held user turn's `task-notification` followup ends with `is_error:true`, `num_turns > 0`
and a root synthetic usage-limit assistant frame from that same result cycle, settle
the held prompt through the existing quota `sessionFailure` path (legacy clients receive
the existing terminal RPC error). Clear that candidate on every result, turn activation,
or later real root assistant frame. Child frames, unrelated autonomous origins, successful
results, zero-turn placeholders and unheld turns do not authorize this repair; cancellation
takes precedence. Release assembly verifies complete input/output hashes and zero-fuzz patch
application. Unmanaged PATH adapters remain unchanged.

**R87 (implemented conservative unknown-reset behavior 2026-10-11; provider timestamp verification remains open) — Only applicable reset evidence can authorize timed continuation.** Decode
Claude `usage_update._meta["_claude/rateLimit"]` separately from context usage; its subscription
`status:"rejected"`, `rateLimitType` and finite `resetsAt` can describe the blocking window only
after the supported source's timestamp unit has a verified provider/primary-code receipt. The
  pinned SDK's number declaration alone does not establish epoch seconds. No supported provider
  adapter currently forwards a timestamp with a verified producer-unit receipt; the implemented
  behavior therefore retains reset as unknown and does not schedule from provider data. If that
  changes, retain reset as unknown until verified; never infer its unit from numeric magnitude.
  Correlate evidence to the same
provider session/executing quota episode, not another
agent, old runtime, model or earlier allowance. Do not substitute an allowed/warning window,
an overage timestamp when ordinary usage is blocked, or an unrelated future reset. If several
applicable exhausted windows all block execution, the reset is the latest of their required
resets; a blocking window with unknown time makes the combined reset unknown. Preserve the
normalized instant in UTC and let clients display timezone. Missing, stale, conflicting,
malformed or uncorrelated data stays unknown. No provider-text date parser, independent login,
extra provider client or prompt-based quota polling is introduced.

**R88 (implemented 2026-10-11) — Quota blocks automatic successor admission.** Persist/source-correlate the
quota interruption before completing owner settlement or admitting held follow-ups, mail/task
activations and room turns. Retain their existing pending input rather than consuming it or
running it immediately into the same quota. The quota terminal path suppresses `runReservedHeld`
and equivalent reserved Steer/successor admission; the claimed interrupted-work continuation takes
priority over retained automatic successors. Explicit accepted manual intervention and the claimed
quota continuation may enter the ordinary turn gate; a successful turn clears the block, a new
quota failure renews it, and an unrelated failure remains needs-attention. Shared turn preparation,
inline-mail confirmation and exact source generation/turn-end fan-out retain TS-01.R31–R32's
contracts. This is neither a permission policy nor a new agent lifecycle state vocabulary.

Implementation: `internal/runtime/session_failure.go`, `internal/runtime/acpmap.go`,
`internal/runtime/quota.go`, `internal/runtime/chat.go`, and `internal/runtime/quota_test.go` cover
terminal classification, exact turn ownership, warning/retry refusal and successor suppression.
`internal/server/quota.go`, `internal/server/quota_dispatch.go`, `internal/server/quota_notice.go`,
and the focused server/state quota tests cover durable settlement and recovery. Current provider
timestamp support remains unknown; the packaged/installed live acceptance in FS-01.A28 is still owed.

**R89 (planned) — Subscription-window views consume verified passive data only.** For
FS-09.R80–R81, normalize a provider/session-scoped observation into at most two display windows,
`five_hour` and `weekly`, each with optional `used_percent`, UTC `reset_at` and `observed_at`.
Validate the source's explicit identity/duration, percentage unit and reset unit before conversion;
do not infer a percentage from a small number or assume Codex primary/secondary window identity.
Claude's full `/usage` validator accepts 0..100 percentages but its passive live declaration gives
no utilization/timestamp unit contract. A field whose units are unverified stays unknown; model/
overage-specific windows cannot silently substitute for all-model Weekly. Receipt/profile tests
must be independent of the mapper and tied to the actual pinned producer or a recorded provider
observation before exposing a value. Update time is the observation time, never HTTP read time.

Consume valid partial Claude `_claude/rateLimit` updates alongside R87 without changing context
usage, transcript authorship, outcomes or quota-interruption eligibility. Hold only the latest two
observations in the existing runtime/session scope; add no durable account history, second
machine-state record or cross-session provider cache. Relaunch/switch/server restart clears the
derived observation; absent/stopped sources expose unknown/unavailable, never auto-wake to read.
Existing live session reads/SSE project observations under TS-03.R61. Complete typed snapshot/
read/refresh remains TBD for Claude and Codex; implement no invented ACP method, hidden `/usage`
or `/status` prompt, parsed command output, private provider-client call or new adapter patch.
Revisit that transport only when an advertised primary wire surface and provider evidence resolve
the wishlist. The chat disclosure uses existing UI primitives, semantic tokens and supported
header layout under TS-08; it adds no new public presentation hook or dynamic-style exception.
**Superseded 2026-11-11 (planned):** R109 replaces this requirement's transport exclusions (no
extension method, no adapter patch) and its TBD; its normalization, validation, scope and
retention rules stand and R109 builds on them.

**R109 (implemented 2026-11-12; packaged live receipts owed) — A negotiated adapter extension returns the provider's typed quota snapshot.**
For FS-09.R83, each packaged adapter gains one reviewed patch adding the request
`_chuck/quota/read {sessionId}` and advertising `_meta.chuck.quotaRead = {version: 1}` in its
initialize response. Chuck calls it only when advertised; an unpatched or newer adapter reads
unsupported, never an error. The patch forwards provider data and maps nothing. Claude calls the
SDK usage control on the session's live query with behaviors skipped
(`sdk.d.ts:3054`, 0.3.286) and returns only `rate_limits_available` and `rate_limits` reduced to
its window members (`five_hour`, `seven_day`, `seven_day_oauth_apps`, `seven_day_opus`,
`seven_day_sonnet` and the `model_scoped` array; `extra_usage` stays); Codex
calls `account/rateLimits/read` and returns only each `RateLimitSnapshot`'s `limitId`, `primary`
and `secondary` windows. Session cost, plan, account id, credits and upsell fields never leave the
adapter. Normalization stays in Go under R89: Claude `five_hour`/`seven_day` carry a 0..100
`utilization` and ISO 8601 `resets_at`; a Codex window is identified only by
`windowDurationMins` (300 → `five_hour`, 10080 → `weekly`) with integer `usedPercent` and
epoch-second `resetsAt` (the pinned adapter's own `resetsAt * 1e3`, `dist/index.js:36196`), and
any other duration or an out-of-range value is unknown. Claude's model-specific weekly windows
(`seven_day_opus`/`seven_day_sonnet` and each `model_scoped` entry, whose family is its
`display_name`) are decoded for R111 only and are never projected. Go decodes the Claude payload
once for both uses, tolerating unknown members; a success it cannot decode is a failed read. Observations live in one in-memory store
keyed by quota scope, the backend id plus R97's frozen routing value (an `unsupported` routing
is its own unshared scope), replacing R89's per-session hold and its ban on a cross-session
cache; the store still survives no server restart and is never persisted. The runtime issues the
call at any session-open completion, at any root turn settlement and once at a stored window's
reset plus R96's buffer, through any live advertising session of that scope, beside any
in-flight prompt, with one call in flight per scope (concurrent triggers join it), a 10-second
bound and no retry; a timeout, RPC error or undecodable answer records a bounded reason and keeps
the previous observation. No client request triggers a call, and no process is started to make one. The call and
its result create no journal event, activity transition, owner change or context-usage update.
Each patch follows the existing reviewed-patch assembly (pinned input and output hashes, zero
fuzz) and ships a contract test run at assembly against the patched bundle, like
`test-claude-quota-patch.mjs`. An adapter bump re-verifies the SDK method, which upstream marks
experimental, and both wire shapes before the patch is carried forward. *Why:* one small typed
passthrough reuses the adapter's authenticated process, so no second provider client, credential
path or command-text parser exists (INV §2/§12/§15).
*As built 2026-11-12:* the patches are `claude-acp-0.85.1-quota-read.patch` and
`codex-acp-2.1.1-quota-read.patch`, applied after each adapter's earlier reviewed patch with a
pinned intermediate hash, and checked by `test-claude-quota-read-patch.mjs` and
`test-codex-quota-read-patch.mjs`. Claude returns `{rate_limits_available, rate_limits}` with
only the window members above; Codex
returns `{snapshots:[{limitId, primary, secondary}]}` with the account's main snapshot first,
and only that first snapshot is normalized. The store lives in `internal/runtime/quota_snapshot.go`.
A running agent's scope is frozen at launch. A stopped agent's scope is resolved once per server
process from the selection its resume would use (`Server.quotaScope`). A scope never read reads
`unavailable` with no reason ("not checked yet"). Passive `_claude/rateLimit` usage updates are
not yet folded into the snapshot. The Codex contract test exercises extracted source, because
importing the bundle starts its server. Real provider responses are unverified until the live
receipts.

**R110 (implemented 2026-11-12; packaged live receipts owed) — A fork point is a recorded agent-message identity sent as fork metadata.** For
FS-01.R58, the runtime records, with each completed root turn's end event, an opaque fork point:
the native session id, the standard ACP `messageId` of that turn's last agent message chunk and
the SHA-256 of that message's text. Turns without a `messageId`, and turns from before this ships,
record none. R65's `session/fork` carries the point as
`_meta.jetbrains.air.fork = {version: 1, messageId, messageFingerprint}`, the only form both
pinned adapters accept (`claude-agent-acp/dist/fork-session.js:7-24`,
`codex-acp/dist/index.js:33447-33522`); both resolve it to an inclusive provider cut (Claude
`upToMessageId`, Codex `lastTurnId`). Because the key is unadvertised and an adapter that ignores
it would silently fork at the latest turn, a fork point is sent only to an adapter whose
initialize identity and version are in Chuck's verified fork-point list (initially Claude ACP
0.85.1 and Codex ACP 2.1.1, extended only with a recorded receipt), and only when the point's
native session id equals the source's current one. The runtime then requires the fork's own
replay to end at an agent message with the same fingerprint; otherwise it deletes the target
under R65 and fails the fork. Provider ids and the `_meta` shape stay inside `internal/runtime`;
callers name a Chuck transcript sequence. A plain Clone sends no fork point and is unchanged.
*Why:* this is an operator-approved exception (2026-11-11) to the standard-ACP-only rule, bounded
by an identity gate and an after-the-fact proof instead of trust in an unadvertised key.
*As built 2026-11-12:* the fingerprint uses the adapters' own `sha256:<hex>` form over the
message text, and the fork point also records the recording adapter's identity, which the
server's turn-end affordance checks; the runtime checks the forking process's identity again.
Because the pinned Codex fork replays nothing, a fork with a fork point always opens the new
session through `session/load` to obtain the replay, as Claude's fork already does. Whether
Codex tolerates that load is unverified until the live receipt. `messageOccurrence` is not sent;
both adapters prefer `messageId` and use the fingerprint only as a fallback. Code:
`internal/runtime/fork.go`, `internal/server/fork_point.go`; fake: `numbered_turns`.

**R111 (implemented 2026-11-12) — Recovery consults the snapshot only as an optional evidence source.** For
FS-01.R59, R96's settlement gains a third, lowest-ranked reset source, `snapshot`: after quota
classification with no structured or text reset, one R109 read on the still-live process may
supply the latest reset among exhausted applicable windows (100 percent used with a future
reset; Claude family windows under R96's model rule). Immediately before the dispatcher admits a
due continuation or starts an R97 check from `scheduled` (a `deferred` retry reads nothing), one
read may move `due_at` to a strictly later reported
reset plus the existing buffer, without charging a check; an equal, earlier or past reset changes
nothing. Both reads go through any live session of the interrupted work's quota scope; with
none, the scope's stored observation is used only if it was read after the interruption, and
otherwise there is no snapshot evidence. No process is started for a read. Every read is bounded
by R109's limit
and every non-success outcome, including unsupported, non-subscription, unknown window and
conflict with failure evidence, returns "no snapshot evidence" to code paths that are otherwise
byte-for-byte the shipped R96/R97 and TS-10.R45–R47 behavior; the snapshot can add or postpone a
schedule but cannot cancel one, mark a check ready, or write a reason code. *Why:* the new route
must be removable without changing recovery outcomes (INV §3/§11).
*As built 2026-11-12:* settlement reads only when the failure has no reset and no credit/plan/spend
intervention text, which stays manual; that read stands in for the turn end's refresh, so the turn
reads once. The pre-check runs in the dispatcher after the claim and before the continuation or
check starts, via `Store.PostponeQuotaToSnapshotReset`, which compares against the stored reset
and keeps the next action, allowance and reason. A Codex window of another duration that is
exhausted, or a Claude exhausted window outside R96's rule, makes the evidence unknown.

**R90 (implemented 2026-10-13) — Use negotiated image input and explicit host-file references.** For
FS-03.R83, extend the existing runtime prompt value to exact text plus immutable ordered attachment
descriptors; text-only internal callers keep the existing semantics. Send, hold, withdraw, stopped
wake and Steer share one content builder and revalidate capability at consumption. Negotiated ACP
`promptCapabilities.image` permits native `{type:"image",data:<base64>,mimeType:<verified>}`
blocks. General-file delivery uses a baseline ACP `resource_link` with a server-generated
local file URI and display name plus a bounded host-generated instruction to read that uploaded
copy through normal tools. No arbitrary binary embedded resource, base64-as-text fallback, adapter
patch, hidden conversion/extraction service or widened provider filesystem permissions is added.
The UI distinguishes native image input from **Agent reads uploaded file**; accepting the message
does not claim a model read/interpreted the file. Permission denial and provider/model rejection
remain visible; unsupported images are never silently converted to filename-only image input.
Steer capability and image input capability are separate gates. Existing native resume and bounded
cross-backend primer semantics remain; switching runtimes does not automatically resubmit historical
images or promise preserved multimodal model context.

**R91 (implemented 2026-10-13) — Normalize assistant image output without inline transcript blobs.** Accept
ACP image content from assistant message chunks and tool-result content in root or child activity.
Validate and persist bounded supplied base64 bytes before emitting normalized `assistant_image`
events (or typed tool-image descriptors), carrying immutable attachment descriptors and existing
activity/tool identity. Preserve ordering among text/image/tool events and isolate decode/storage
failure to the image. URI-only local image output uses explicit activation under TS-05.R26;
URI-only remote output remains an inert unavailable-image reference and triggers no network fetch.
Native session-load replay must not duplicate retained images; use the existing replay gate and
provider identity where supplied. Only capabilities the runtime actually negotiates are exposed.
Pinned adapter schema/source tests and credentialed Claude/Codex image-send, file-read and Steer
receipts are distinct closure evidence; fake peers alone do not establish live provider support.
Native image base64 expansion must fit bounded ACP frames: at most 36 MiB per transport frame
for this feature. Before storage, each incoming frame admits at most 10 images, 10 MiB decoded per
image and 25 MiB decoded aggregate. Decode through bounded readers; malformed, oversized and
overflow images become typed unavailable image entries, with normalized fanout capped at 10 images
per frame. Keep transcript records at their existing 8 MiB limit because blobs live outside NDJSON.
The real transport and fake-peer frame bounds match; tests cover frame limits and maximum-size input
and output. Never use an unlimited reader to accommodate images.

**R92 (implemented 2026-10-13) — Permission modes are the session's own advertisement.** For
FS-03.R88, decode the mode list from `session/new`, `session/load`, `session/fork` and
`config_option_update`: a select config option in ACP's `mode` category wins (set through
`session/set_config_option`), and the older `modes` field is the fallback (set through
`session/set_mode`). Keep at most 16 options, ids up to 64 bytes, names 40 and descriptions 160
runes. `current_mode_update` moves only to an advertised id. The list is live per-session state
like available commands: never persisted, never a transcript event, decoded again on every launch
or resume (INV §1/§3). Mode updates have their own lock and never wait on the agent lock, because
the transport delivers notifications on the read goroutine and adapters announce a new mode before
answering the request that set it. An empty set reply preserves any provider mode update received
during the call, including one repeating the previous value; only without such an update may it
fall back to the requested mode. A response whose reported mode differs from the request is
`ErrSettingIgnored`. Claude 0.59.0's mode option is source-checked; the Codex mode shape and live
provider receipts remain unverified.

### Peer transcript reads and human-approved Stop

**R93 — Peer inspection extends the existing MCP authority.** For FS-06.R39–R40,
register `read_agent_transcript(agent_id, since_seq?, cursor?)` on the same scoped `/mcp` server.
`agent_id` must be an exact durable Chuck identity, never a name, path or provider session id.
`since_seq` defaults to zero and is nonnegative; it selects later events and cannot accompany a
cursor. The first read captures the source's highest complete normalized sequence and complete
physical file prefix. Return `{agent_id, source, snapshot_last_seq, text, complete, next_cursor?}`;
`source` contains bounded name/project/interface and running/archived identity metadata. Empty or
never-recorded history returns empty text and `complete:true`; an unknown identity returns
`agent_not_found`, and a real I/O failure returns `transcript_unavailable`, never empty success.
Content is chronological through the fixed prefix; new activity is fetched by a new read, optionally
using `since_seq:snapshot_last_seq`. No watch, provider call or native-history import is added.

Reuse the context transcript renderer/page writer and `transcript.ProjectEvent`, separating the
pure range renderer from reference/grant authorization rather than routing the peer read through
`share_context` or manufacturing a grant. Both read surfaces retain the same semantic rendering,
child-activity separation and malformed/unknown/oversized-record markers. Page text is at most
32 KiB, UTF-8 safe; adjacent assistant deltas are emitted incrementally, never accumulated as a
whole reply. Record decoding keeps the existing 8 MiB bound. Continuation cursors are at most
1 KiB and carry only version, agent id, fixed sequence/file-prefix bounds, a fingerprint of the
prefix bytes and rendered byte offset; recheck identity, bounds and fingerprint on every page, so a
replaced prefix of the same length and maximum sequence returns `transcript_unavailable`. A record
skipped after the last readable event of the prefix is marked whenever it follows `since_seq`. Reject malformed, mismatched, impossible, past-end or
mid-rune positions with `invalid_cursor`. A cursor is a position, not authority, and remains usable
after restart while its append-only source prefix exists. No server-side snapshot cache is needed.
Each scan checks request cancellation; admit at most eight peer transcript scans server-wide,
refusing excess with `peer_control_busy` instead of queuing unbounded work.

Extend `list_agents` with optional `scope:"history"`, exact `project`, `limit` (default 20,
1..50) and opaque cursor (at most 1 KiB). History scope queries durable identities with bounded
SQL/keyset pagination by creation time descending then agent id, including archived projects and
agents; bind the cursor to caller and filters and check `rows.Err()`. Keep existing `include_self`
and exact `state` filtering. Return bounded identity/lifecycle metadata and `next_cursor` when
needed; never transcript content or credentials. Omitted scope preserves the existing addressable
directory and output semantics; history-only paging arguments without history scope are invalid.
Neither directory changes mail resolution or wake eligibility. Reads/discovery do not consume the
mail budget. FS-06.A28/A32 and FS-15.A8 verify these boundaries.

**R94 — Peer Stop is withheld by a host-owned permission.** Register
`stop_agent(agent_id, reason)` on the same MCP authority. Require exact target id and a nonblank
reason of at most 1,000 runes. Bind requester id/generation/current turn from the live session;
reject self and unknown targets before creating a prompt. Resolve target execution identity from
the registry and durable running row (generation, PID/start identity for an orphan), never from
arguments. A genuinely stopped target returns `already_stopped` without a prompt; a missing runtime
handle alone is not proof that it is stopped. Conflicting or unverifiable execution state refuses
without killing anything; a live orphan PID with no recorded kernel birth, or whose birth cannot be
read, is unverifiable (FS-01.R54). A PID whose birth differs from the record was reused, so the
recorded target is already stopped.

Extend the existing runtime pending-permission mechanism with a host-decision waiter, rather than
adding another approval inbox, MCP elicitation dependency or fake ACP request. Mint an opaque
host request id distinct from adapter tool-call ids. Emit ordinary `permission_request` with
`origin:"chuck_peer_stop"`, `auto_approved:false`, bounded server-derived requester/target identity
and the attributed reason. Its options are only `allow_once` and `reject_once`, labelled
Approve once and Deny. Set the requester to `waiting_input`; the MCP handler awaits that decision
without holding runtime, registry, lifecycle or quota locks. Admit one outstanding peer Stop per
requester and at most 32 server-wide; excess returns `peer_control_busy`. Retain its admission slot
through any stop execution, releasing it on completion, denial, request cancellation, turn end or
generation teardown. Reuse the optional permission deadline and default-off timer.

The existing `/permission` endpoint and `takePending` single-winner path resolve the host waiter;
ordinary ACP option/response handling stays separate. Persist/publish the resolution and requester
status before releasing the waiter; a decision whose resolution cannot be appended and synced ends
the request as cancelled and returns an error to the decider. A settler that claims the request
before it is published waits, so the request and waiting status always precede its resolution. Provider `allow_once`, `allow_always`, native bypass mode,
Chuck's registered-tool exemption and skip-permissions can at most admit the MCP invocation;
none resolves this host record. MCP input has no approval, approver or target-generation field.
Only the existing operator decision path can select approve. A browser reload retains a live
pending record; server restart restores no waiter or executable approval. Replay folds unresolved
host requests from an ended generation to cancelled before offering controls. FS-06.A29–A31 are
the acceptance authority, including a real Claude/Codex manual receipt of the host gate.

**R95 — Approved Stop reuses lifecycle admission and reports effects honestly.**
At stop admission, atomically claim the approved request once and verify that the requester still
has the captured generation/turn. Serialize that admission against pending-request cancellation;
the winner determines whether Stop may proceed. Do not hold lifecycle claims while awaiting a
human. Acquire the ordinary target quota/lifecycle claims, recheck captured target execution
identity under those claims, then call the same `stopAgentClaimed` path as operator Stop.
Never implement a separate process kill or cleanup path. A target that stopped meanwhile is an
idempotent no-op; a replacement generation invalidates approval even under the same agent id.
A lifecycle conflict refuses rather than waiting to stop a later process. Once Stop is admitted,
later cancellation cannot undo an effect already in progress. The target's ordinary task,
pipeline, room, quota and registration behavior stays authoritative.

Return `{ok:true, agent_id, request_id?, outcome:"stopped"|"already_stopped"}` only for those
confirmed outcomes. Denial, timeout or cancellation uses `peer_stop_denied`/`peer_stop_cancelled`;
stale approval uses `peer_stop_stale`; execution or audit failure uses `peer_stop_failed` with
`effect:"unchanged"|"stopped"|"unknown"`. Never describe a partial Stop as no effect or return a
generic retryable error after process termination. Host audit records, described by TS-02.R49,
retain the decision separately from execution success; a lost MCP response cannot authorize a
new generation or replay a stop. All results follow FS-17, including text/structured parity and
its planned refusal classes. No automatic retry, resume, group control or new public Stop route
is added. FS-06.A30–A32 cover execution, uncertainty, managed-work parity and lifecycle races.

**R96 (implemented 2026-10-17; live receipt owed under FS-01.A28/A31) — Normalize reset provenance after independent terminal quota classification.** For
FS-01.R48, extend R86's shared result/update/RPC settlement decoder with bounded reset evidence;
do not infer quota from a date, HTTP 429 or generic RPC error. Retain the existing 16 KiB failure
envelope and 2,048-rune text limits. Examine only the classified provider failure's title/details
and recognized RPC message/data fields for that exact executing root session/turn; do not search
transcripts, stderr, children or load replay. Carry RPC evidence through both ordinary and
activation error completions rather than completing only a synthetic error result. Match negotiated
failure revisions before combining text with earlier failure observations.

Prefer applicable structured evidence, then a verified provider-specific text grammar. Claude
ACP 0.85.1 forwards native 2.1.286 epoch seconds in `_claude/rateLimit`; the hashed producer/schema
receipt in [the investigation](../../features/QUOTA-RESET-FALLBACK-2026-10-16.md) establishes units
independently of SDK declarations. Decode it separately from context usage and retain R87's
rejected-window/model/overage applicability checks: rejected `five_hour`/`seven_day` windows apply
to every model; `seven_day_opus`/`seven_day_sonnet` apply only when the same update's
`_claude/model` is that family (another family's window is ignored, an unstamped one is unknown);
overage and unrecognized rejected windows, or an applicable window without a valid time, make the
turn's combined reset unknown. Do not infer a complete snapshot or pick an
unrelated future window. A conflict within applicable evidence remains unknown rather than
silently choosing whichever source gives a convenient future time. R96 replaces R87's no-text-parser
and unverified-pinned-unit exclusions when implemented; unrelated subscription-view R89 stays deferred.

Claude rejected-error reset clauses use English local hour/minute, optional month/day/year and
an IANA timezone suffix. Time-only means a unique future candidate within 24 elapsed hours, including
tomorrow; missing year means the observation year. Capture observation time when the provider
frame arrives, not when a later server settlement runs. Codex 0.159.3's terminal `try again at` suffix
uses process-local hour/minute/AM-PM for today, otherwise month/ordinal-day/year/time. It supplies
no zone: resolve only from the effective provider process timezone captured for that turn. Never
use the browser zone or roll a past Codex time into tomorrow. Reject unsupported zones/formats,
multiple candidate instants, DST gaps/folds, stale values and midnight-boundary uncertainty. A
provider version/format whose semantics lack a receipt stays unknown; do not guess epoch units,
locale order or year rollover. Preserve UTC reset separately from due time; due is reset plus
60 seconds. Text represents minute precision: a structured second-resolution instant inside that
same displayed minute is consistent, not a conflict. Claude's producer truncates seconds, so a
time-only clause observed inside its displayed minute also fits tomorrow and stays unknown unless
structured evidence falls inside one candidate minute. Present-but-unusable text (several distinct
clauses, unparseable or stale) is conflicting evidence, never treated as absent beside a structured
reset. Source-version, observation-time and scope evidence are internal, bounded provenance,
not raw provider payloads exposed to clients. FS-01.A31/A28 verify the producer and delivery contract.

**R97 (implemented 2026-10-17; live receipts owed under FS-01.A34) — Quota checks use isolated sessions on the existing ACP integration.** For
FS-01.R49–R51, add a narrowly scoped runtime check operation, reusing adapter executable selection,
process/environment composition, ACP transport, negotiation, session configuration and failure
decoders. Do not call normal agent Start/Resume, load/fork the original session, register a Chuck
agent/hook/MCP identity, or install the ordinary event sink. Derive the check from frozen provider
selection and quota-relevant model/routing/profile options; omit work instructions, additional
roots, attachments, task/room payload and coordination credentials. Use a temporary minimal cwd
and a fixed request to reply `OK` without tools, then require a real model response plus successful
terminal completion without typed failure. Local command success, login status, usage percentages,
empty `end_turn` or an automatic fallback to another model/auth route are not admission proof.
If removing work context changes provider/account routing and equivalence cannot be established,
return unsupported rather than checking another quota. No quota/readiness result enters transcript,
preview, notification, owner-settlement or inline-mail paths.

Use a separate short-lived adapter process, not another session multiplexed into the working
agent's configured process: its global instruction/MCP overlay and notification routing belong to
that agent. Reuse the existing launch helpers without copying their ordinary registration side
effects. Advertise only needed ACP capabilities (including AIR failure); deny permission/elicitation
requests, supply no host file/terminal capability or Chuck MCP server, and reject unexpected tool
activity as an inconclusive check. An empty ACP MCP list alone does not disable ambient configured
servers in pinned Codex (`createSessionConfig` returns its existing config when the list is empty);
the check's process overlay must exclude those servers and original Chuck hook/token delivery while
preserving authentication/routing. The existing JSON `CODEX_CONFIG` overlay can disable each known
effective server with `mcp_servers.<name>.enabled:false` (pinned native `config/src/mcp_types.rs`);
servers named in the overlay itself count in both its nested and dotted override shapes
(`mcp_servers.<name>.<field>`), and a quoted/dotted or non-object server entry is ambiguous.
Do not mutate the shared profile or replace its authentication home. Unknown effective configuration
layers make isolation unsupported rather than permission to assume servers are absent.
Profile tests verify this boundary; unsupported isolation stays
manual rather than broadening permissions. Claude supports explicit `persistSession:false`,
`tools:[]`, `strictMcpConfig:true` and `settingSources:[]` through its existing
`_meta.claudeCode.options`: pinned ACP 0.85.1 defaults to user/project/local settings, which carry
CLAUDE.md instructions, hooks, plugins and MCP. The routing keys those layers would have applied to
the interrupted work (`env`, `model`, `apiKeyHelper`, `awsAuthRefresh`, `awsCredentialExport`,
`forceLoginMethod`, `forceLoginOrgUUID`, `modelOverrides`, `availableModels`; user settings, then
the work cwd's project and local settings) travel as the check's programmatic `settings`, so a
native-inherited model (empty provider model ID) is still the model checked. A live original's
routing is read once at its launch and frozen with its selection; a resume's is read when the
selection is resolved. The routing is part of the selection fingerprint. An
unreadable layer, or routing that would replace the adapter's own `CLAUDE_MODEL_CONFIG` settings
tier, is unsupported. Do not use `--bare` or a fresh auth home as an account-preserving shortcut.

The checked selection is the one the continuation would use: while the original process lives,
its launch-frozen provider environment and model (Backend Settings edits never retarget a running
process); otherwise the resume derivation from the current catalog and session snapshot. A
continuation authorized by a ready check revalidates that selection under admission and holds
`check_unsupported` when it changed or cannot be proved (the checked fingerprint is process
memory, so a restart between check and continuation holds). Cleanup retries use the selection
that created the probe, or the current derivation after a restart.

Codex uses ordinary ACP `session/new`, not invented ephemeral metadata. Before its one real probe
prompt, use the advertised local `/rename Chuck quota check` command and corroborate the explicit
name update; otherwise refuse the probe rather than permit an extra automatic title-model turn.
The operator accepts native archive retention: delete/archive the exact probe session, then close
the process. Claude closes/disposes its non-persistent session. Bound each entire check to 60 seconds
plus a separate 5-second cleanup grace; cap retained reply text at 4 KiB and failure/stderr tails at
16 KiB each. Cancel then close/terminate the owned process group on timeout/disable/Stop; one common
cleanup owns session/cwd/pipes/process release on all exits. Record exact probe session identity
before prompting so cleanup can be retried without loading or prompting it. A lost create response
or failed cleanup is explicit uncertainty, never permission to delete guessed provider sessions.
No new authenticated side client, native prompt CLI path, adapter patch or subscription scraper is
introduced. FS-01.A34 requires real same-profile, isolation, naming and retention receipts.

**R98 (implemented 2026-10-17) — Later tool input is recorded as a call update.** An adapter may
surface a call before its input exists (Claude's streamed `tool_use` starts as a `tool_call` with
`{}`) and refine it with status-less `tool_call_update` frames carrying `rawInput` and `title`.
A frame with a non-empty object `rawInput` or a non-empty `title` emits a durable
`tool_call_update` event `{tool_call_id, name, title, args}`; earlier events are never rewritten.
The runtime fills `name` from the call it already saw and drops an update whose title and args
equal the last recorded pair for that call, so repeated in-progress frames add nothing; that
per-call memory ends with the call's result or its owner's end: a root call's turn settling (or
the next turn starting), or a child call's activity reaching a terminal state. A call that started
with no owning turn (a native background continuation) keeps its memory until its result. The
memory is bounded (64 open calls, 4 MiB of title+args); past either bound the oldest call is
forgotten and its later updates drop like an unknown call's. Consumers treat the update as the
call's current input: transcript projection exposes its args like a call's (recent-history primer,
context links; never search text, FS-05.R41),
the indexer tracks files and commands from it (an update counts one edit for the file it names
unless the same call already counted that file, so distinct calls to one file each count and move
its recency; its per-call memory ends at the call's result, a turn end for root calls, or a
terminal activity state), the UI folds it into the matching `tool_call` and
never renders it alone, and Think Tank capture records it, withholding Chuck's own tool input.

**R99 (implemented 2026-10-17) — A failed tool call keeps its reason from `rawOutput`.** Codex ACP
(1.1.2 and the pinned 2.1.1) completes an MCP call with no `content` and
`rawOutput: {result, error: {message}}`, so a refused call (for example "MCP tool call requires
approval, but approval policy is never") otherwise reaches the transcript as a failed result with
null content. When a terminal `failed` `tool_call_update` carries no content blocks and its
`rawOutput.error.message` is a string, the runtime records the trimmed message, clipped to 2,000
runes, as the tool result's `error`; the status and content stay as the adapter sent them. That is
the only decoded shape: any other `rawOutput` (absent, a string, a string `error`, a `result` only)
leaves `error` empty, and `rawOutput` is never copied into user-facing text as raw JSON
(INV §8/§11/§12). The tool line's failure reason reads `error` when content is empty
(FS-03.R108).

**R100 — Native observations carry independent history/control authority.** Replace
the combined history/control event sink with TS-01.R39's committed-history publisher and typed
control observer. History publication remains the same runtime.Event/SSE shape; an internal
observation adds canonical/index outcome and captured generation/turn. Provider progress is not
native adoption evidence merely because the adapter acknowledged configuration. Run controllers
outside runtime/journal locks and check current task/room/quota authority. A room capture with a
failed canonical source marks its exact attempt failed/held or retains a retryable recovery
obligation if that database write fails. Retry the idempotent exact-attempt failure transition,
never its activity append (whose commit may already have happened). That attempt cannot later
finalize as accepted. Already
committed task-result cleanup still runs. TS-01.R39's ordered, reentrant-safe control dispatcher
settles turn-end before admitting its held successor. Load replay remains
excluded from both new history and new control effects under R50.

**R101 — Provider preparation follows a concrete purpose/delivery table.** For TS-01.R40:
fresh/resume preserve the provider's native guidance and append the applicable frozen persona,
bridge and runtime suffix; native fork on a provider that persists instructions (Codex) omits those
layers, retaining the source contract and installing only required generation-scoped
directories/MCP. A Claude fork load carries the source's resume layers, since pinned
`claude-agent-acp` defaults to the bare preset without `_meta.systemPrompt` (decided 2026-10-20).
A Claude fork is then loaded with the supported new generation's MCP/directories before
configuration or first prompt, with compensating delete on failure; older peers return an
unregistered ID that only this load opens. Codex fork process config must not replace inherited
instructions.
*Implementation (fork only):* `LaunchSpec.Purpose()` derives fresh/resume/fork; `codexLaunchEnv`
leaves a fork's overlay untouched; `openFork` sends a Claude fork `claudeSessionMeta` without
`resume`, then loads its id with `sessionLoadParams` (deleting it on failure). A clone freezes its source's persona, contract and launch object.

Quota checks keep R97's authentication home, routing, no-work, bounded lifetime and named archival
rules. Project every effective config layer/overlay into proven routing/auth/model settings and
explicitly suppress work instruction/MCP/tool sources by a supported override; unknown inseparable
sources return unsupported. An empty ACP server list or empty generated prompt does not prove
native setup isolation. Do not copy authentication into a new home or mutate shared work config.
*Implementation (Codex check only):* `withCodexCheckIsolation` always emits `CODEX_CONFIG` with
`developer_instructions = ""`, drops instruction-file/compact-prompt/base `instructions` keys, and
refuses when a native layer sets such a key or a profile-scoped instruction, or the check's home
holds a nonblank `AGENTS.md`/`AGENTS.override.md` (loaded by a separate home provider no overlay key
suppresses). Live adoption of the blank override is unproved.

Resolve the actual trusted Codex project chain from repository root through nested cwd with native
precedence before additive guidance, using bounded approved reads and pinned-native independent
fixtures. Unsupported selected roots/profiles obey TS-07.R19, without a new home/auth loader.
*Implementation (ancestor layers only):* `configsource.CodexDeveloperInstructions` reads each
`.codex/config.toml` from the nearest `project_root_markers` ancestor (default `.git`) down to cwd.
The markers follow native precedence across pre-project layers — system `config.toml`, user config,
the child's `CODEX_CONFIG` overlay, then home and system `managed_config.toml` — and a malformed
layer fails the launch closed.
Steer requires reviewed artifact capability evidence for `idleBehavior:promptRequired`: accept
the release's exact verified patched artifact or an equivalently reviewed source artifact. A
version string or steering advertisement alone is insufficient. Source artifacts lacking proof
withhold/refuse Steer; ordinary Send continues. No unowned detached turn or automatic resubmission
is an acceptable fallback. Native adoption/live gates remain independent of artifact proof.
*Implementation (Steer only):* a Codex session reports Steer only when `LaunchCommand` selects the
managed entrypoint whose SHA-256 equals the release's patched hash (`backend.CodexACPPatchedSHA256`,
test-locked to `assemble.sh`); a PATH `codex-acp` withholds Steer (`ErrSteeringUnsupported`, before
any adapter call). No equivalently-reviewed source artifact is recognised yet; Claude is not gated.

**R102 — External terminal bootstrap and control use exact owned handles.** Extend
TabSpec with stable agent/generation machine identity. tmux/iTerm2 call the same hidden bootstrap
with only an owner-only launch-record path in argv; the record contains bounded exact argv/env/cwd,
generation and a random one-use nonce. Resolve the hidden command through the current Chuck
executable/bundle, including installed packaging tests. Shell `exec` in the newly owned view
preserves its dedicated foreground process group/TTY; the bootstrap validates that ownership,
writes an owner-only nonce-bound PID/PGID/birth/TTY handshake, closes/removes consumed
secret input, and execs the selected provider with that environment, not tmux server globals.
The parent independently verifies OS proof/driver handle and bounded handshake before success; failure
terminates only that owned launch and removes its artifacts. Never put secret env values into
tmux `-e` args, AppleScript command text or persisted driver IDs.

Use agent/generation-derived bounded tmux session names and exact driver session IDs; titles are
cosmetic. Close only the owned process group/session, never an unrelated window/tab. A driver that
is statically unsupported returns `terminal_unavailable` before source teardown, with no fallback.
Dynamic handshake failure after a switch has stopped its source uses existing truthful rollback
and compensation; preflight cannot prove a target process that has not started. No successful
operation may lack identity, observation or orphan control. Bootstrap invocation is internal only and not an agent tool
or public operator workflow. Validate actual iTerm foreground/exec and tmux environment semantics
through FS-07.A12; fixtures cannot claim native support.

**R103 (implemented 2026-10-26) — Ordinary Codex chats spend no model turn on native titles.**
Chuck owns the displayed agent name (FS-01) and drops native title-only `session_info_update`.
The pinned Codex ACP otherwise starts one background title-model turn after a new or forked
conversation's first successful prompt. Before any model prompt, the shared chat start names that
native conversation explicitly with the adapter's locally handled `/rename <agent name>` (bounded,
whitespace-collapsed; R97's explicit-name seam). Resume keeps its native name. Naming failure only
forgoes the saving and never fails launch; it is not a Chuck rename and is not re-synced.

**R104 (implemented 2026-10-27) — The runtime publishes its open background-task count.** The chat runtime
already counts each generation's running tasks, including native-child tasks, in
`agentState.openTasks` (bounded by `maxOpenTasks`, `internal/runtime/tasks.go`). Every status
write carries that count into TS-02.R59's column, as `lastContext().applyTo` carries context,
reading both inside the serialized status-write lock so a row built earlier cannot restore an
older count; after a task's spawn or terminal update is emitted, the runtime republishes the count through the
same read-modify-write and `touchState` seam as `republishContext`, without changing state,
detail, trace or busy-since. A new generation starts at zero; resume/clone fencing stays a
transcript projection (FS-01.R36). No provider protocol, event or Stop semantics change (R64).
*Verify:* fake ACP runtime tests that spawn, finish and stop root and child tasks and assert the
published count and an unchanged status state, plus a busy row built at count 1 and written
after a real terminal update that must publish count 0.

**R105 (implemented 2026-10-30; live receipt owed under FS-01.A37) — Terminal RPC quota refusals join the shared settlement classifier.** For
FS-01.R55, extend R86/R96's completion boundary to recognize supported provider-owned terminal
`session/prompt` RPC errors when AIR quota metadata is absent. Use one bounded classifier for
ordinary prompts, reserved activations and R97's isolated checks. Prefer validated AIR policy;
an explicit newer non-quota, retryable or cancelled outcome must not be overridden by matching
prose. A fallback requires a verified provider-specific terminal quota carrier and supported
quota category/error grammar, not RPC `-32603`, a date, HTTP 429 or a substring alone.
Supported Claude cases use `data.errorKind` values `billing_error`/`account_on_hold`, or the
verified native quota-error prefix/grammar in the terminal RPC message when categorical
evidence is absent or unrecognized, or is `rate_limit`: the native CLI categorizes its own
usage-limit refusal `rate_limit` (replayed 2026-11-07 with CLI 2.1.296 through Claude ACP 0.59.0
and 0.85.1), while plain 429 throttling carries the CLI's `API Error: …` text and stays
excluded. Any other explicit recognized non-quota category remains excluded. Codex's supported fallback uses
`data.codexErrorInfo:usageLimitExceeded`; generic throttling is excluded. The native text
grammar is a fallback only at this provider-owned terminal boundary, never a general transcript
classifier. Bind its normalized failure identity deterministically to the captured source
generation/executing turn, so duplicate processing has one episode. Preserve R96's 16 KiB envelope and 2,048-rune text
bounds, arrival-time observation, root ownership and replay exclusion. Do not classify streamed
assistant text, user/tool content, stderr or child events. Unsupported carriers stay ordinary
errors. Persist quota/owner state and block automatic successors before turn-end fan-out under
R88; failed persistence remains visible and does not admit follow-ups. Quota-only RPC refusal
is unsuccessful completion, never inline-mail confirmation or a continuation-success notice.

**R106 — retired 2026-10-30:** unshipped named-session probe policy replaced by R107.

**R107 (implemented 2026-10-30; live receipt owed under FS-01.A39) — Extract recovery instants independently of the surrounding error sentence.**
For FS-01.R57, extend R96's shared bounded reset resolver after R86/R105 independently
establish quota exhaustion. Prefer applicable structured evidence; otherwise tokenize date/time
candidates in that exact terminal provider failure without requiring `· resets`, `try again at`
or another fixed sentence. Support 12-hour clocks with optional minutes and case-insensitive
AM/PM, 24-hour `HH:mm`, ISO calendar dates and English month/day dates, with optional year
under the existing verified provider convention. Support explicit IANA zones and numeric UTC
offsets; an omitted zone uses only the verified effective provider process zone. Normalize to
UTC using the failure's captured arrival time, never the browser zone or later settlement time;
a terminal RPC error's arrival is stamped when the transport decodes it, before persistence or
logging. Every date and zone qualifier attached to a clock, before or after it in any order,
must agree; a conflicting or unconsumed date/zone qualifier leaves the reset unknown rather
than falling back to the process zone. Time-only date resolution retains R96's provider conventions: Claude's unique future candidate
within 24 elapsed hours; Codex's same local date unless a date is explicit. An unsupported date
order, ambiguous year/date, DST gap/fold, conflicting zone or several distinct unexplained
candidates leaves the reset unknown. Equivalent repeated timestamps are one candidate. A clock
alone does not establish quota; URL components, version numbers and unrelated numeric fields
are not time evidence; a numeric slash date is unsupported only beside a clock, so a usage
fraction such as `3/5 used` elsewhere does not veto a valid reset. No generic locale guessing, model inference or transcript scan is added.

Keep R96's structured/window applicability and conflict checks, except that a reported session
reset beside a monthly spend refusal is explicitly allowed to supply the recovery target under
FS-01.R57; this is permission to try, not a claim that every blocking window clears. A valid
future target takes precedence over the text-only spend-intervention hold for that attempt.
Carry it in existing `QuotaEvidence.ResetAt`/`ResetSource` and the equivalent check result, with
no new hint field or public correlation shape. Shared ordinary/activation/probe paths use the
same resolver. The existing buffer and anti-loop checks apply after normalization. Explicit
spend refusals without a usable target retain manual recovery. Retain the 16 KiB envelope and
2,048-rune text bounds; no date extraction from arbitrary assistant/user/tool text, children,
stderr or replay. Verify changed prose/punctuation and clock/date forms independently from
quota classification, using source-backed provider carriers and explicit expected instants.

### Mail visibility for the person

**R108 (implemented 2026-11-12) — Chuck records the mail it serves as display-only notice detail.** For
FS-06.R45, add optional `NoticeData.mail` to R80's `notice` event, with origin `chuck_mail`:
`{direction: "received"|"sent"|"read", messages: [MailDetail], error?: {code, message}, truncated}`.
`MailDetail` has `message_id?`, `from_name?`/`from_address?`, `to_name?`/`to_address?`, `subject`,
`body`, `created_at?` and `wake`, taken from `state.Message` through `runtime.MailDetailFromMessage`
or from the accepted send. The messaging server reports each record through
`SetMailRecordSink`; `internal/server/mail_records.go` appends it. Chuck records the
detail itself because the provider-recorded tool events are not a complete source. In Chuck's own
transcripts (checked 2026-11-11, `~/.chuck/sessions`), Codex saves `content: null` for both mail
tool results. Claude saves `args: {}` on the `send_message` call, so its arguments are present
only when a permission request also recorded them.

- **Received:** `inlineMailNotice` adds `direction:"received"` and exactly the messages that turn
  supplied. The title and description stay R38's summary.
- **Sent and read:** after the mail store commits a `send_message` or `check_messages` for a
  token-bound chat caller, and before the MCP response returns, the messaging service appends one
  history-only notice to that caller's transcript. It generalizes the peer-Stop
  `appendPeerNotice`/`commitNotice` seam. A refused send records the attempted recipient,
  subject and body, with `error` set to the refusal code and message. A read records the
  returned messages.
- **Failure handling:** if the record cannot be appended, the send or read itself still
  succeeds and its result is unchanged. Chuck logs a content-free warning, never a body, and the
  line simply cannot be expanded. A caller without a durable chat transcript, such as a terminal
  agent, gets no record.
- **Bounds:** keep the existing mail limits (8,000-character body, subject cap, 15-message inline
  batch, 50-message read). Clip the serialized detail to 64 KiB and set `truncated` when anything
  is clipped. First bound each header and error field to 1,000 characters, since a refused send
  carries unvalidated fields and its refusal can quote them. Then drop bodies from the last
  message backward, keeping headers. Drop trailing messages only if headers alone still exceed
  the limit. The tool's own refusal is unchanged.
- **Agent views stay unchanged:** the notice keeps `transcript.ProjectEvent`'s metadata
  disposition (`internal/transcript/project.go`). Recording therefore never reaches agent
  context, R93 peer reads, context links, primers, search, the card preview, unread counts,
  notifications or wakes. Do not change that disposition.
- **Retention:** the detail lives and is deleted with the transcript. Existing transcripts are
  not backfilled.

**R112 (implemented 2026-11-24) — Setup, refresh, and Save & check share provider readiness.** For
FS-04.R62–R63 and FS-09.R84, use R15, R71–R72 and R75's fixed probes, execution environment and
provider resolution through one target-scoped operation. Use the same person-owned native
authentication origin that launch uses. Keep the existing Codex session-home and one-way profile
preparation rules. The readiness probe performs no model turn, native configuration bind, login
or executable source switch. Report missing or invalid executable, positive not-signed-in
evidence, known incompatibility, or an unavailable check independently. A timeout, unrecognized
status, or missing observation never means sign-in is needed. Positive readiness does not
promise model entitlement or launch success. A valid credential cannot make an unresolved
executable ready. Reuse TS-03.R53's two process-wide probe slots and
R72's deadline. Admit at most one in-flight readiness check per configured target and selection.
Keep at most the latest matching in-memory result per configured target, expiring it after
R72's 60 seconds. Key it to the catalog revision and resolved executable identity and fence late
results against config change, removal or executable replacement. Retry rechecks the affected
target even after a failed observation. There is no periodic provider probe or credential cache.

**R113 (implemented 2026-11-20; packaged live receipts owed) — Edit prepares an isolated replacement context before changing selection.**
For FS-01.R61, extend the native fork/start seam to prepare an unsent candidate for the same
Chuck agent. For a later user turn, resolve its preceding active completed root turn and use
R65/R110's native fork with the frozen source session and execution contract. Prove the
candidate contains the complete retained turn and no part of the replaced turn before it
can be committed. Retain R110's identity/version gate and replay fingerprint check, and extend
the packaged adapter's boundary resolution where the final assistant-message id precedes
kept native tool-result or structured-output entries. Such a cut must include those entries
through the actual retained turn boundary. A text fingerprint alone proves only the visible
reply endpoint, so it cannot authorize a known incomplete native boundary. An unprovable
boundary returns edit_unavailable. Record the adapter-specific complete-turn proof and its
packaged-provider receipt before enabling that adapter's Edit affordance.

The packaged adapter extends R110's existing fork response with private
_meta.chuck.completeTurn = {version:1, sourceMessageId, complete:true} only after resolving and
forking the entire retained native turn. Chuck requires an exact match with the requested
source point plus the existing target replay proof. For Claude, resolve to the last retained
chain entry, including an end-turn tool_result or structured_output attachment, and reject
an ambiguous attribution to a turn. For Codex, use the containing lastTurnId and verify the
native fork retains that complete turn. This extends the existing packaged fork patch with a
contract test per adapter and no new RPC method. A missing proof keeps later-turn Edit
unavailable with a reason to use the supported package. Plain Clone and message Fork retain
R110's existing compatibility. The initialize result advertises the optional private
_meta.chuck.completeTurnForkVersion = 1; normalize it into stored runtime capabilities with
legacy default zero for preflight affordances and verify it again on the preparing peer.
First-turn Edit uses the fresh-context path below.

A kept turn's recorded fork point keeps naming the native session that produced it. Each
committed edit relates its old session to its candidate for the turns before its superseded
range, so a fork point in that chain is in the current provider context; a runtime switch
breaks the chain. Edit and message Fork at such a point fork the point's own retained session,
under the same replay fingerprint proof, so the replacement message can be edited again.

For the first user turn, prepare a fresh native session with exactly the source's frozen
initial configuration and startup context, including HistoryPrimer and guidance-delivery
semantics. Use the existing fresh-start composer and preparation-purpose rules rather than a
fabricated empty fork or current mutable defaults. No active turn precedes a first message, so
outside a forked conversation its original bridge is empty: a backend switch after the message
rebuilt the stored HistoryPrimer from that message, and one before it held no active turn, so
neither is reused. A fork's bridge is reused only when no backend switch followed the message.
An unavailable original startup artifact makes the context unprovable and returns an
unavailable-context reason. Candidate setup/load
replay is private, turn-free and bounded by ordinary startup deadlines. It must not write a new Chuck agent,
copy or discard the source transcript, perform work, or add a user-visible clone marker.
After the lifecycle transition commits, its ordinary person turn receives the revised text
and original attachments under the same input request id. Before commit, failed candidates
are stopped through normal teardown and their provider session is deleted best-effort, with
bounded diagnostic evidence for failed cleanup. The old native session remains retained for
recovery under the existing native-history policy. This choice reuses verified fork/start
machinery to preserve source context before commit; it makes no claim that direct native
rewind is impossible. Verify retained facts, omitted old reply, first-turn context and
complete native kept-turn payloads on each supported packaged adapter (FS-01.A43; INV §2/§4/§12/§15/§20).

**R114 (implemented 2026-11-27; packaged live receipt owed) — A prompt folded into another cycle still settles.**
For FS-03.R8 and FS-01.R19, a queued `session/prompt` that Claude Code absorbs into another
processing cycle, either an autonomous `task-notification` followup or a running user turn,
receives no echo or result of its own. Pinned 0.85.1 records its `command_lifecycle` terminal
frame only, so the prompt RPC never returns and the agent stays Busy. The managed adapter
applies a version-locked `+chuck.4` repair. A `completed` frame whose `command_uuid` names an
unsettled turn resolves it with `end_turn`. A still-queued turn gets zero usage, because its
cycle's cost was already reported as that cycle's usage update. A turn that its replay echo
activated gets its own accumulated usage, unless it is held, steering, cancelled or settling. A
fresh turn's own result settles or holds it before that frame. No other terminal state,
autonomous result, idle or text settles a folded prompt. Held and steered turns keep their lanes.
`cancelled` stays owned by `cancel()`. The repair adds no protocol surface or `_meta`. Release
assembly verifies zero-fuzz application and the complete output hash after the earlier
patches, then runs `test-claude-absorbed-prompt-patch.mjs`. Unmanaged PATH adapters are unchanged
and keep Cancel as the operator recovery (INV §1/§6/§8/§12/§20).

**R115 (implemented 2026-11-29; packaged signed-in receipt owed) — Installed Antigravity is its own ACP chat adapter.** For FS-09.R87,
register `antigravity-acp` in the existing adapter and catalog paths. Separate starter
templates from fresh-home membership where `StarterBackend` currently derives both from
`DefaultBackends`. Item-scoped creation adds one editable Gemini starter model
(`gemini-4-hydrogen`, the default family a personally signed-in 1.5.20 offers; it refuses the loopback fixture's `gemini-3.1-pro` as unknown). Retain FS-09.R3 when creating the first
backend in an empty catalog. Preserve populated catalogs and their defaults on upgrade.
Settings, API validation and launch-support projections must agree on the new type.
Use the installed-executable search shared with provider setup, including the official
`~/.local/bin/agy` location for a packaged Mac launch with a sparse PATH. Probe and launch
the same resolved executable with the operator's native authentication environment.
An initialize reply or a list of sign-in methods establishes protocol compatibility only.
Use R9/R112's bounded, redacted outcome for an unavailable credential check. An explicit
authentication refusal directs the person to sign in with `agy` and retry. Chuck leaves
interactive OAuth and credential storage to the operator's CLI. Offer chat only. Capability
controls such as fast mode, effort, steering and native fork require their own verified Chuck
contract before they can be offered for this adapter.

**R116 (implemented 2026-11-29; packaged signed-in receipt owed) — Configure the restored Antigravity conversation before admitting a turn.**
Launch the resolved executable as `agy acp --process-per-session` in the shared process group.
Pass each composed additional directory with its own `--add-dir` argument. On both
`session/new` and `session/load`, supply the frozen project cwd and the current generation's
scoped HTTP MCP registration, including its actual named header. Append the composed start
instructions through the advertised `_meta.antigravity.systemPrompt.append` capability;
preserve the native prompt and the existing lifetime rules for standing and one-shot guidance.
Use the native session ID for same-backend resume. An explicit cross-backend switch follows
the shared history-primer handoff and its existing target preflight and rollback contract.
R50 suppresses native replay at the transcript boundary.

For either start path, apply the catalog's **provider model string** using the session's
advertised `model` option and the ordered R47 configuration step. Require the returned model
option's fresh `currentValue` to match the requested value before opening the runtime for
turns. A stale advertisement or empty success reply cannot confirm this adapter. Apply this
readback requirement to Antigravity across chat, wake, task and pipeline starts.
A missing required capability, load refusal, model refusal,
timeout or mismatched readback tears down the candidate and its registration. Keep the
previously committed agent, native ID and history available for repair and retry. Report
the failed stage and, for a model error, the selected model, with bounded guidance that never
includes the peer's message or data (R12). Preserve R22's startup bounds, including on the
model call.

**R117 (implemented 2026-11-29; unattended Chuck-action approval gated) — Antigravity uses the shared permission gate and scoped action authority.**
Route streamed tool activity, permission requests, turn cancellation and terminal outcomes
through the shared chat runtime. Honor the frozen skip policy. With ordinary approvals,
select the provider's single-use option under R41–R43 only when the provider-supplied identity
uniquely identifies the registered Chuck server and an action in its composed inventory.
Antigravity 1.5.20 emitted a flattened `toolCall.name` and a human-readable `title` in the
fixture. Display text, parsing a prefix, or comparing an ambiguous flattened name cannot establish
origin. An unproved mapping stays on the ordinary approval path. FS-09.A56 verifies that path
and the unrelated-server control. Keep the existing
generation-bound HTTP authorization and the separate host decision for a peer Stop.
Under `--process-per-session`, the signed-in 1.5.20 front process sends peer requests with
string JSON-RPC ids (`"jetski-acp-front:2"`); the shared transport echoes a string or numeric
request id exactly and drops a frame whose id has any other JSON type before dispatch.
No 1.5.20 frame proves origin, so every Chuck action on this adapter uses ordinary approval, and
unattended settlement depends on the frozen skip policy until a provider identity does.
On 2026-12-09 the operator accepted this as the supported scope and closed ARCH-POST027-1:
unattended Chuck-action settlement under ordinary approvals is not promised for Antigravity
until a provider identity proves origin.

**R118 (implemented 2026-12-02; refusal-fallback model recording 2026-12-03) — Agent questions use standard ACP form elicitation.** For FS-03.R124–R130,
chat-session initialize adds `clientCapabilities.elicitation: {form: {}}`. It never offers `url`.
For form mode only, this replaces R62's exclusion of an elicitation UI. The isolated quota check
keeps its current capabilities and still answers `-32601`. `onRequest` routes `elicitation/create`
to a question gate that shares the permission gate's pending registry, mutex, published barrier
and single-winner claim. A pending question is held there under its own kind, never in a parallel
gate (INV §2/§5). Other methods still return `-32601`.

*Admission.* Accept only `mode:"form"` with a session scope that `scopeFor` knows. A child's
`toolCallId` maps through R63's composite id. An unknown child gets `{action:"cancel"}`. A
request-scoped, URL or custom mode is declined with a bounded log line and no card. Normalize
`requestedSchema` into an ordered field list, treating `null` as omitted as ACP requires. The supported kinds are:
- plain string, with optional `format` (`email`, `uri`, `date` or `date-time`), `minLength`,
  `maxLength` and `default`;
- single choice: a string with `enum` or titled `oneOf`;
- `number` and `integer`, with `minimum`, `maximum` and `default`;
- `boolean`, with `default`;
- multiple choice: an `array` whose items use `enum` or titled `anyOf`, with `minItems`,
  `maxItems` and `default`.

Keep each field's `title`, `description`, `required` membership and option descriptions. A
question is unrenderable if any of these hold:
- it has any other property type or `pattern`;
- it names an unknown `required` key, has duplicate option values or has a default that breaks
  its own constraints;
- it has more than 16 fields or more than 32 options in a field;
- its message is over 4 KiB, a title or description is over 1 KiB, or its params are over
  64 KiB.

Chuck answers an unrenderable question with `{action:"decline"}` and emits one `notice`
(TS-03.R97). Ignore `_meta`, with one exception: a string property whose `_meta.codex.isSecret` is
exactly `true` is a secret field (operator-approved 2026-12-01). An absent or other value means
not secret. The flag applies only to text fields and is ignored on other kinds. Discard a
secret field's default before validating defaults or retaining the field. Codex 2.1.1
marks every user-input question required. Because Chuck already advertises AIR v1 under R62,
Codex sends no separate **Other** option. A Codex choice question is therefore answered with one
of its options plus the optional note field, and a Codex free-text question with required text
(FS-03.R125). Claude 0.85.1's optional **Other** field is ordinary text. Codex offers
`request_user_input` only in Plan collaboration mode or when the `default_mode_request_user_input`
feature is enabled in Codex's own configuration. This precondition was observed in the pinned
binary's strings, and the implementation verifies it. Chuck changes neither setting.

*Holding.* Mint an opaque question id (`q_` plus 128 random bits) and never reuse the JSON-RPC
id (INV §23). Hold the request, scope, normalized fields and a five-minute timer that starts at
receipt. `CHUCK_QUESTION_TIMEOUT` overrides the timer in tests only. Emit `question_request`
with `expires_at`, then close the published barrier. If the record fails to commit, decline the
question at once, log the agent and question id, and show no card (INV §8/§15). While any permission or question is pending,
status composition reports `waiting_input` with detail `Question` or the permission detail.
`PERMISSION_TIMEOUT`, `skipPerms` and the R41–R43 exemption never resolve a question.

Each pending entry carries its kind. `Permission()` and the question route claim only their own
kind, and an id of the other kind returns `409` without being claimed. Cancel, Stop, turn end and
the exit drain resolve each entry by its kind and emit that kind's resolution event. After any
resolution, the status detail is recomputed from the entries that remain.

*Resolution.* Each outcome claims the question once, marks it resolved, restores status, emits
`question_resolved`, and then answers the peer while its transport is open:
- **answered:** `{action:"accept", content}`. `content` holds only known keys, values of the
  declared JSON type and no empty optional fields.
- **skipped** and **timed_out:** `{action:"decline"}`.
- **cancelled:** `{action:"cancel"}`. Cancel resolves pending questions before `session/cancel`
  is sent. Stop and the process-exit drain resolve them the same way.
- **withdrawn:** a `$/cancel_request` notification whose `requestId` equals the held JSON-RPC
  id. Compare them as JSON values. Chuck answers it with error `-32800`. Other
  `$/cancel_request` frames are ignored. A prompt turn that ends while a question is still held
  also resolves it as withdrawn, answered with `{action:"cancel"}`. A `$/cancel_request` that
  arrives after the claim is ignored. The card keeps its outcome even if the adapter has already
  continued without input, for example when Codex's own expiry races a Submit.

The answer validator runs before the claim. An invalid submission leaves the question pending and
untouched. The adapter's own abandonment, for example Claude's `Tool use aborted`, is reported
through its ordinary tool events. When the person accepts Claude's refusal-fallback offer, the
adapter reports the new model in a model-category `config_option_update`. Chuck records that
value as the agent's current model for status, quota attribution and resume (INV §20). The root
update's full option list replaces the live advertisement. A changed model value reported during
an executing turn, outside replay, moves the live quota selection and reaches one server owner. Startup configures a private
advertisement and publishes it under the agent lock, so earlier option updates are ignored. The
owner keeps each agent's latest report and drains reports in order. Under the lifecycle claim,
unless a different generation now owns the running row, that owner
maps the value to the catalogue entry whose provider model, or else whose key, matches it. It
then commits identity, the session snapshot and an explicit contract choice in one transaction,
and republishes the agent. Effort or fast mode the new model does not offer reverts to its
defaults. A value outside the catalogue cannot be named or resumed, so it is logged and left
unrecorded. The same path records a provider-run model command. Logs
record agent, question id, outcome and field keys, never
the message or values (INV §22). Verify fake-ACP races for answer against timeout, Cancel,
withdrawal and process exit. Also verify that a child question is held, that an unrenderable
schema is declined with exactly one notice, that secret values are absent from transcript, log
and projection, and that the quota check refuses the method. The credentialed FS-03.A101 run uses
both pinned adapters with no patch (INV §2/§5/§8/§15/§16/§18/§19/§22/§23).

### Managed ACP refresh without a product protocol migration

**R119 (implemented 2026-12-09; live child-event capture owed under FS-09.A57) — Refresh one managed stack while retaining ACP v1 and existing owners.**
For FS-09.R89–R91, move the packaged baseline to Claude ACP 0.115.1 and Codex ACP 2.13.0
under TS-06.R37. This supersedes R79's version pins when shipped. Keep initialize protocol
version 1, the shared Transport, LaunchSpec/start preparation, generation-scoped registration,
question/permission gate, normalized events, journal and typed turn settlement. No alternative
runtime, provider client, credential path, history store or background compatibility service is
introduced. Existing HTTP MCP authority and ordinary approvals remain R6–R7/R41–R43; do not
offer MCP-over-ACP, cursor/rewind, async questions or v2 merely because the adapter supports them.

Preserve R63's legacy child event contract by explicitly offering
`nativeSubagentSessions` in the existing AIR v1 capability list alongside the current subagent
offer, and require its matching peer advertisement before enabling that route. Both target
adapters document this legacy route; it remains `subagent_spawned`/`subagent_state_update`, not
standard `subagent_update`/`session_message`. This amends R62's offered list only for the already
implemented native-child feature. Capture live/replay child events and their request scopes
against the target adapters before shipping. Preserve root/child permission routing, bounded
activity maps, terminal states and async-task root-session Stop. A changed capability shape must
not silently flatten or drop previously supported child traffic. R118's existing blocking form
question lifecycle remains. Target Codex enables async questions with the same form capability;
there is no separate opt-in. Before R118's admission/ignored-metadata handling, recognize
`_meta.codex.delivery:"async"` and return a bounded JSON-RPC `-32602` unsupported-async error,
log the typed reason and emit the existing **Question not shown** notice without a card or
pending waiter. This is an explicit exception to R118's ignored metadata for rejection only.
Do not return form `decline` or `cancel`: the adapter turns those responses into model feedback
and can steer running work. Real-adapter rejection tests must prove no reply, steer or idle
turn is created; ordinary blocking forms still pass the existing gate unchanged. If the target
does not honor this error without side effects, a minimal reviewed adapter guard must suppress
async conversion before exposure; unchanged ownership is a shipping gate, not a waived promise.

**R120 (implemented 2026-12-09; live Steer receipts owed under FS-09.A57) — Upstream idle steering replaces the Codex patch, not host admission.**
Keep `_session/steering` and `_meta.steering.idleBehavior:"promptRequired"`. Target Codex's
upstream no-consumption implementation replaces the version-locked steering patch only after a
real-adapter contract covers idle, running, completion-race and plan-approval cases. The general
`_meta.steering.supported` flag does not prove this optional behavior. Rebind the existing
managed-artifact verification to the refreshed final artifact and keep source/PATH adapters
conservatively unavailable where this behavior lacks proof; no frontend version table or new
compatibility registry. Required native-provider feature checks remain R77.

`injected` keeps the acknowledged input with its executing turn. `promptRequired` leaves it
host-owned: the existing admission path waits for the original prompt/permission lifecycle to
release its slot before issuing the ordinary prompt with that same receipt. No speculative
prompt retry, detached adapter-owned turn, duplicate usage settlement or reinterpretation of
Send as Steer is introduced. Transport failure after dispatch remains uncertain delivery under
the existing receipt contract; absence of a response never means safe-to-resend.

**R121 (implemented 2026-12-09; credentialed persona/settings receipts owed under FS-09.A58) — Session setup shares verified initial settings and additive instructions.**
For peers advertising `sessionCapabilities.options`, send initial `configOptions` on
new/load/fork using the existing adapter-declared ids and selected values, model before effort
before Fast. Do not call `session/options` in this refresh: Claude's preview can create a query
and run SessionStart hooks, so it is not a side-effect-free setup read. No preview UI, mutable
catalog discovery or new persisted configuration is added. Initial option entries
use ACP v1 `configId` and string selection values; do not offer boolean config options unless
their end-to-end delivery is implemented. The target adapters may skip stale/refused initial
values. Normalize the final setup response through the existing advertisement/readback machinery;
when a fork is followed by its replay load, the load's response supersedes the fork's;
only confirmed values skip their existing post-session configuration. Missing or mismatched
values take the existing bounded configure/readback/refusal path before prompt admission.
Required model/effort settings retain fail-before-prompt behavior; unavailable/refused Fast
retains R45 and FS-09.R55/R57's normal-speed fallback with Fast recorded off. Live changes use the existing
`session/set_config_option` path. Peers without initial-option support retain that path without
an unsupported request. All new startup calls share ordinary cancellation and timeout bounds.

Codex's advertised standard experimental `systemPrompt` supports text append only. For a fresh
session using the verified managed target, compose `LaunchSpec.StartSystemPrompt()` once as
`systemPrompt:{mode:"append",content:[{type:"text",text:composedText}]}`, preserving native
instructions and the user's existing developer instructions. Do not also place that same Chuck
text in `CODEX_CONFIG.developer_instructions`. Keep unrelated CODEX_CONFIG keys and the original
user developer-instruction baseline. Choose this delivery before spawning from the existing
preparation purpose and verified managed identity, then require initialize to advertise
`sessionCapabilities.systemPrompt` before sending it. A missing required advertisement fails
before session setup; no post-dispatch route fallback occurs. Source/PATH starts retain the
existing overlay, and restored managed sessions also retain it in this refresh. One shared
delivery choice covers new/load/fork and process setup, including wake and task/pipeline starts.
R65/R101's inherited Codex fork context gains no new primer. A process restart resends the
appropriate frozen execution contract once.

Upstream changed instructions on a persisted session/fork become model-visible at the next
compaction and may reject busy sessions. Before replacing the current overlay on restore,
prove parity with the existing R69/R101 prompt-snapshot contract, including awareness and
task guidance; that replacement is deferred here. Never retry an uncertain setup using another
delivery route. Do not force compaction, rewrite history, duplicate appended text or report immediate
instruction effectiveness from a setup acknowledgement. Claude keeps R69's native-preset append
route unless equivalent standard append delivery is proven for all affected purposes. This
qualifies R18/R19/R47/R69's delivery mechanisms when shipped, not their settings, prompt ownership
or native-instruction guarantees.

**R122 (implemented 2026-12-09; live quota/Edit receipts owed under FS-09.A57/A59) — Rebase necessary patches and preserve fork and settlement evidence.**
Audit each existing patch against the exact target source and retain one recorded disposition:

| Patch | Default disposition for this refresh | Removal evidence |
|---|---|---|
| Codex idle-safe steering | Replace with upstream under R120 | Same no-consumption contract and race checks |
| Claude background quota | Rebase unless upstream preserves the same held/background refusal | Run the existing background-quota regression against unpatched target and native boundary |
| Claude/Codex quota read | Rebase both R109 passthroughs | A proven equivalent typed read; token usage is insufficient |
| Claude/Codex complete-turn fork | Rebase both R113 proofs | Equivalent complete retained native boundary and exact source identity; cursor presence is insufficient |
| Claude absorbed prompt | Rebase unless upstream settles the same command UUID | Existing absorbed/active/held/steered/cancelled fixtures against unpatched target |

Preserve each patch's privacy reduction, negotiated advertisement and lifecycle effect. R109
must recheck the Claude experimental SDK usage call and Codex account read with the new native
providers; no raw plan/account/credential data is exposed. Any changed native payload is decoded
at the existing boundary with independently captured fixtures. R113 still requires exact private
complete-turn proof and the fork's replay fingerprint. Where the target adapter opens the fork
inside `session/fork`, a failed opening never returns the copy's id, so the Claude complete-turn
patch deletes that copy best-effort before rejecting. Reverify R110's message-id/fingerprint
metadata on the target versions before updating the existing verified-identity list. Read old
stored fork points from the pre-refresh verified identities without changing their recorded
source identity; separately verify the target peer can resolve them. A target-version allowlist
alone does not make an older point compatible. Unprovable points fail before replacement.

Keep Claude's fork-open/load path and Codex's proof replay load unless target evidence proves a
redundant open can be omitted while retaining this generation's MCP/directory registration,
settings and complete replay verification. No cursor recording or in-place rewind is added.
Existing source context remains authoritative until the isolated Edit candidate is verified and
the current lifecycle claim commits it; failure deletes only the candidate best-effort. A patch
that cannot be rebased or proven redundant blocks shipping this refresh rather than disabling
an existing managed-stack feature. Keep correlated bounded diagnostics and original unresolved
provider gates; no synthetic check closes a credentialed gate.

### Native rewind Edit and cursor fork

Both pinned adapters (Claude ACP 0.115.1 and Codex ACP 2.13.0, first shipped in 0.112.0 and
2.12.0) implement ACP's unstable session cursors and the AIR `_session/rewind` method. Claude
rewinds with the Agent SDK's `resumeSessionAt` and records the cut in a per-session
`rewind.json`. Codex rewinds with app-server `thread/revert`, which writes and selects a new
rollout. Each keeps the provider session id, cuts only at whole turns and persists the cut across
restart. Neither rewinds files. The operator approved this AIR method for Edit and cursor forks
for Fork from here on 2026-12-09. The research and measurements are retained in the project's
shared resources under `research/`. These requirements qualify R110, R113 and R122, and
TS-01.R51's candidate replacement, Stop and Cancel clauses for later-turn Edit, when shipped.
They do not change Clone.

**R126 (implemented 2026-12-09) — Record a provider conversation point for each root turn.** Offer the v1
`clientCapabilities.session.cursors` capability and add `sessionRewind` to the existing
`_meta.jetbrains.air` client capability list. Normalize the peer's advertised AIR
`sessionRewind` into the stored runtime capabilities, defaulting to unsupported. Never infer
it from backend type or version (INV §11/§12). Retain the first `cursor_update` received on the
current native session after Chuck sends a root prompt and before that turn ends, attributing
it to that root turn by launch generation. A second, different cursor in the same turn, such
as one for another client's message, voids the turn's point. Store the opaque `cursorId`, its
`fork` and `rewind` capability flags and the native session id. Persist it before the turn's
end event is published. Ignore cursors from load replay, other sessions and subagent sessions;
never synthesize a cursor. The cursor stays valid across Stop, restart and resume of the same
native session, because both adapters resolve it from stored history. A cursor names the
boundary before its own turn, so the first turn has none, and Claude marks none for a message
beginning with `/`. A turn
whose cursor is superseded by a committed revision is never offered as a point. Provider ids
stay inside `internal/runtime` and the record described by TS-02.R72; callers name a Chuck
transcript sequence.

**R127 (implemented 2026-12-09; retirement of the R113 later-turn path awaits FS-01.A45 receipts) — Later-turn Edit rewinds the current session through one durable decision.**
For FS-01.R63, keep TS-01.R51's lifecycle claim, idle-turn reservation, preconditions and
receipt ownership, and replace R113's later-turn fork candidate. The selected turn must be the
latest active root turn, its R126 cursor must carry `rewind` and name the current native session,
and the runtime must advertise `sessionRewind`. A stopped chat first resumes through
the ordinary start path under the edit reservation. Persist `rewinding` with the cursor before
sending `_session/rewind {sessionId, cursorId}` (INV §15). Then classify the outcome:

| Rewind outcome | Next state | Observable result |
|---|---|---|
| `{rewound:true}` | TS-02.R69 committing, then committed and dispatched under the same request id | Revised turn in the same provider session |
| `{rewound:false, reason}`, or error -32601/-32602/-32002 | Aborted; nothing changed | FS-01.R63 reason; Edit again and Discard |
| Any other error, timeout, transport loss or runtime exit | `rewinding` remains; admission held for this agent | Editing-in-progress status until read-back |

Map `busy` and `backgroundWork` to the existing what-must-settle reason, `beforeCompaction` and
`clearedContext` to the compaction reason, -32601 to unsupported runtime, -32602 to a stale
point, and other refusals to provider refusal. Read-back tears down the uncertain generation
and resumes through the ordinary `session/load` replay, deciding by where the replay ends. If
it ends at the selected turn's recorded final agent-message fingerprint, abort as refused. If
it ends at the preceding active turn's fingerprint and does not announce the selected turn's
cursor, commit and continue under TS-02.R69's committed recovery. When the two fingerprints are
equal the ending fits both histories, so cursors alone decide: the selected turn's cursor aborts,
and its absence commits only when the replay announces an earlier active turn's cursor in the
same session. A replay whose cursor collector dropped evidence cannot establish that the
selected cursor is absent. Any other ending keeps
`rewinding` with an actionable unresolved-history reason. A failed load also keeps `rewinding`
and the ordinary resume failure. While `rewinding`, Clone, Fork, Edit, switch runtime and all
input admission are unavailable with the editing-in-progress reason. Resume retries read-back,
and Archive and Delete remain available. Only a chat replay reads back, so while a rewind awaits
read-back or its committed completion, Resume refuses any other interface and switch runtime
refuses, before launching or changing the agent's runtime identity. Startup reads back only agents that were running;
a stopped agent reads back on its next resume. A response or replay from a replaced
generation decides nothing (INV §23). Stop during `rewinding` stops the runtime and leaves
read-back to the next resume; Cancel cannot withdraw a sent rewind. These replace TS-01.R51's
pre-decision Stop/Cancel abort for a sent rewind. No candidate runtime replaces the source; the
current generation stays the owner. The rewind itself starts no inference, so it is not
quota-held.
Once the provider recalls the earlier context and the revised message, and excludes the
replaced reply, under FS-01.A45, retire R113's later-turn fork path, the private
`completeTurnForkVersion` advertisement and both complete-turn fork patches under R122.
First-turn Edit keeps R113's fresh-context path. Edit stays unavailable on runtimes without
`sessionRewind`; there is no fork fallback.
*As built 2026-12-09:* `busy` maps to the agent-busy reason and `backgroundWork` to the
background-work reason; the cursor is read by the selected message's sequence. A committed
read-back during the edit dispatches the replacement; one during a later resume releases it
under TS-02.R69. An unresolved read-back stops the agent again and fails the resume with the
reason. An approved peer Stop after the decision is stale, as for a replaced generation, even
though the rewind kept the process.
*As built 2026-12-10 (NATIVE-REWIND-2/-3):* Resume also finishes a rewind edit left `committing` or
undispatched `committed` by a failed completion, through TS-02.R69's completion and single
recovery submission, before admitting work. If that cannot finish, the agent stops again and the
resume fails with a retryable reason; a completion that fails during the edit itself also stops
the agent. A peer Stop approval is bound to the conversation's history revision as well as the
execution. It is rechecked before any running edit is interrupted and again under the
lifecycle claim, so an edit that finished before the approval is not stopped by it.

**R128 (implemented 2026-12-09) — Fork from here forks at the following turn's cursor.** For FS-01.R64,
message Fork at completed turn K sends standard `session/fork` with `cursorId` set to the R126
cursor of the next active root turn in the current native session, when that cursor carries
`fork`. Fork at the latest completed turn sends R65's plain fork. Retain R110's replay
fingerprint proof: the fork's replay must end at turn K's recorded final agent message, or
the target is deleted and the fork fails. Turn K therefore needs a recorded final agent-message
fingerprint. No adapter identity or version allowlist applies to the cursor route. A turn without a following cursor uses R110's recorded fork point only when
R110's existing identity gate accepts it; otherwise the action is unavailable with a reason.
Do not combine `cursorId` with `_meta.jetbrains.air.fork`. Clone is unchanged. Every Fork from here
target, including the latest turn's plain fork, must be a completed turn; a cancelled or failed
turn is refused with the not-a-turn-boundary reason whatever route follows it.
*As built 2026-12-09:* a turn end copied into a clone keeps its reply fingerprint, never its
provider identity, so a cursor fork ending at a copied turn can still be proved.

**R129 (implemented 2026-12-09; cache shares recorded by FS-01.A45/A46 receipts) — Persistent forks accept the measured provider cache behavior.** Measured on
2026-12-09 against the pinned adapters with a warm 63–80k-token context, rewind's next turn
read 93–99.8% from cache on both providers. A persistent Claude fork's first turn read 98%.
A persistent Codex fork's first turn read 21%, only the shared instruction prefix, and recovered
on its second turn. Codex 0.172.0 derives `prompt_cache_key` and the routing `session-id` header
from the new thread id, and `thread/fork` exposes no inheritance option. Ephemeral and prediction
forks cannot be resumed and do not satisfy Chuck's frozen start. Chuck therefore adds no cache
override, header rewrite, patched Codex binary or Claude scratchpad override. FS-01.A45/A46
receipts record the cached-input share. A Claude fork regression, the known upstream session-id
system-prompt risk, is a finding at the next adapter refresh. Recheck the Codex limitation when
`thread/fork` exposes cache inheritance; the ACP Wait-list tracks it.

### Antigravity integration by operation

These extensions build on R115–R117. Test the installed 1.5.20 baseline and an identified candidate
with the relevant native operation. Record executable version, platform, interface, auth mode,
redacted advertisements, normalized results and disposition per operation. Fake ACP verifies Chuck's
refusal, race and recovery behavior. A packaged receipt verifies the provider effect. When a
required primitive is absent, retain the existing refusal, record the missing upstream contract and
keep the affected slice open. Other operations in that unit may ship independently.

**R130 (partially implemented, provider qualification owed) — Set up Antigravity and select models.** Use the item-scoped create operation and
returned backend ID in both setup paths. Route readiness, login, discovery and launch through one
effective executable/environment selection. Detect supported subcommands before calling them.
Accept command and flag listings from either stdout or stderr of a successful bounded help
probe. Parse the model catalog from stdout alone (R150). Use
bounded, noninteractive status for readiness and reserve interactive login for the operator's
terminal; older installations retain the unknown-status/try-chat path. Read provider model IDs via a
bounded CLI catalog (R150). ACP catalog discovery requires separate qualification (R151).
Merge using the catalog revision and the
existing add-only merge. Derive effort/Fast from verified per-interface delivery, apply model first,
refresh options, confirm required settings before turn admission and retain normal-speed fallback
for optional Fast. Negotiate permission mode per live session. On start and resume, fold the
confirmed model's rebuilt mode list in ACP wire order with permission-mode notifications.
A current-mode update changes only the selection within the choices available at that point.
A complete config list without a mode option withdraws any previous config-backed choices.
For runtime sign-in refusals, name the saved backend and model catalog keys in the terminal
recovery command so login uses the refused launch's selection. Share the resulting support
projection with launch forms, validation and CLI. First-chat creation goes through the same
item-scoped API as Add backend. The saved-backend refresh handler owns recheck and model
import. First chat can request it automatically under TS-03.R100. Check-only leaves the
catalog untouched. A stale catalog revision requires a reload before
merging. Prefer the CLI's `login --status`, `login` and `models` commands when qualified. The
status result establishes sign-in only. On older CLIs retain `agy acp --login` in the operator's
terminal and a launch-time check. Never open an interactive login during a server-side refresh.
Read command help before running optional verbs or flags. New entries inherit the saved model
environment used for discovery, so launch reaches that same provider scope. If the CLI supplies
no qualified list, manual model entry remains usable. Without verified ACP effort or
Fast delivery, those controls stay unavailable in the shared support projection.

**R131 (planned) — Display Antigravity quota and recover interrupted work.** Qualify display
and recovery by operation under R115–R117.

The fixture projection consumes already captured account/route and selection proof. It has no
production usage reader until FS-09.A61 qualifies a candidate. Fixture inputs define Chuck's
projection boundary without presuming a native wire format or making a display receipt recovery
authority.

- **Display source.** Resolve installed `agy` through `providerLaunchLayer` and
  `providerexec.AdapterForBackend` using the dashboard's model-over-backend-over-inherited PATH
  and discovery fallbacks. Capture the executable actually launched as ACP, its resolved target
  identity, working directory and effective auth/profile/routing inputs from the composed launch.
  Use that executable and equivalent effective context for the standalone read. Probe for the
  actual `usage` verb and `--json` support with bounded noninteractive help, rejecting generic
  exit-zero help. Require bounded, successfully decoded output with validated group/window IDs,
  units, values and reset instants when present. Use the R109 deadline, output bound and single
  read in flight per proven backend/account-route scope. Start, terminal turn and eligible reset
  are the only triggers. Exclude API-key routes and leave unknown auth or response shape
  unavailable. A conversation command, model turn, interactive login or approval is outside this
  read path. Pin the exact candidate binary identity/version/platform and provider contract or
  sanitized native receipt. Versioned documentation establishes a candidate, while isolated
  provider evidence must demonstrate command behavior, attribution and exact model mapping.
- **Attribution and projection.** Require positive provider evidence of the same effective
  account and quota route for standalone usage and the live ACP session, either through comparable
  provider identity/route evidence or a qualified binding that constrains both to the same profile
  and detects or excludes rebind. Matching launch environment, path, profile name, backend ID or
  signed-in status alone is insufficient. Join the current provider-confirmed native model ID to
  exactly one provider-declared group using membership from the source or a provider-pinned exact
  ID mapping for that build and route. Reject ambiguous, missing and alias-only matches.
  Capture launch generation and account/route/model/group binding at read admission, revalidate
  at publication, and invalidate subscriptions on reconnect, rebind, selection change or lost
  proof. Discard late results from superseded bindings. Keep stale windows on read failure only
  with positive attribution. Resolve a stopped projection from matching in-memory data only
  when the stopped selection remains provably bound. Projection reads never start a process.
  All four surfaces use the same normalized `subscription_quota` with
  `provider: "antigravity"`, an opaque process-local `scope_id` and a bounded `model_group`
  identifier and label. Keep `five_hour`, `weekly` and `used_percent` compatible and allow
  optional `remaining_count`. Derive a share only with a known denominator. Never expose
  account, route, credentials or internal keys. The observations and grouping IDs live in
  memory only and grant no recovery authority.
- **Recovery source.** Qualify the exact typed terminal carrier from a packaged signed-in
  receipt on the identified build/interface and normalize it at the existing ACP terminal
  classifier before generic settlement. Require current root RPC/turn, session and generation
  attribution and an exhausted subscription quota outcome. Warnings, recovered retries,
  ordinary throttling, context/output caps, child frames and old generations carry no such
  authority. Reuse `ObserveOwnedQuota` and TS-10.R39–R47 once qualified. Require provider-proven
  reset semantics for that account, route, model/group and all blocking windows. Use the latest
  applicable future reset plus the existing 60-second buffer. Follow R96/R111 precedence
  (qualified structured failure evidence, then qualified terminal text, then optional snapshot).
  Text needs independently proven terminal reset semantics and unambiguous applicability.
  Conflicting or incomplete failure evidence, old timestamps and explicit intervention do not
  become automatic retries. An optional snapshot reset needs separate provider qualification
  that the complete set of applicable blocking windows is known, their exhaustion is explicit
  (including provider-defined exhausted zero counts), and their reset instants are authoritative.
  Require a matching observation from at or after the interruption. Apply R111 only to fill
  absent failure reset evidence or to defer a due action to a strictly later reset. A display
  success, expired observation or timer alone never grants readiness.
- **Isolated check.** If an authoritative reset is unavailable, only separately qualified R97
  isolation can authorize a check. Require the same account/route and confirmed native model/group,
  provider-enforced exclusion of ambient tools, hooks and MCP, a real target-model turn with a
  typed result and exact disposal or proven non-persistence. Save cleanup responsibility before the
  probe turn. Use the existing hourly interval, six-check chain budget and bounded disposal.
  Only current success with cleanup settled grants one continuation. Persist the independently
  confirmed check selection on the exact finished attempt, requiring the Antigravity provider
  and isolated-check route and a match to the episode's source selection. Legacy ready rows
  without that receipt grant no Antigravity continuation. Ambiguous reset/selection
  evidence grants no authority, explicit intervention stays manual, and absent primitives leave
  recovery held. A signed-in receipt must confirm the real terminal carrier and the chosen
  reset or isolated-check route through one current-owner continuation.
- **Admission and restart.** Store the minimum non-secret provider-backed selection evidence and
  provenance with the durable episode, source generation/turn and current owner. A process-local
  display scope ID cannot reconstruct that proof. Bind authority to the qualified executable,
  interface, account/route, confirmed native model and group. If safe durable equivalence is unavailable,
  restored work holds for attention. For both known reset and check-ready routes, revalidate
  policy, episode/revision/attempt, current task/stage/room owner and selection against the same
  live or frozen Resume composition that will execute. Stopped legacy work uses the provider
  type that Resume resolves from the current catalog, including when a backend ID has been retained
  across a type change. An Antigravity Resume requires qualified selection proof before wake.
  Revalidate before wake/check and again
  after Resume handshake and confirmed selection, under the existing owner/claim admission
  guards immediately before original-work delivery. An accepted control invalidates the captured
  claim/context and a refused control leaves it eligible. If provider account continuity cannot
  be established through the provider boundary, hold. Reconcile unstarted claims and uncertain
  delivery under TS-10.R43/R47, retaining exact check cleanup and never replaying uncertain work.
  Keep existing provider limits, linked room-attempt authority and R117 ordinary approvals.
  The shared episode records the qualified recovery route with a bounded, non-secret selection
  digest. A missing current verifier holds the claim, including after restart. The fixture
  supplies equivalent evidence at preflight and admission without activating a native route.

**R132 (planned) — Clone, fork and edit Antigravity conversations.** Reuse the shared lifecycle,
fork, edit and receipt owners. Apply these additional checks only to Antigravity.

The fake ACP profile exercises a versioned complete-prefix attestation, a conditional
fork bound to the expected native head and an attempt-correlated cleanup handshake. Its
historical point uses the following turn's cursor. It reports a rewound prefix on the
original session and can attest the same complete boundary on load after the write
advertisement is withdrawn. These fixture wire shapes establish Chuck's evidence handling
only. Native activation requires equivalent provider evidence.

**Qualification and admission.** Runtime intersects the per-route FS-09.A62 qualification
(exact launched executable identity, ACP interface and qualified provider/auth scope), the
current peer's required advertisements and the evidence for the current source session and
active revision. A version, fork bit or AIR rewind bit alone grants no action. A fixture
profile exists only in the test harness. Share the normalized route decision between dashboard,
message affordances and direct admission. Use the following route prerequisites in addition
to the existing busy, permission, queue and owner guards:

| Route | Required advertisement and qualified behavior | Required source evidence |
|---|---|---|
| Clone or latest-reply Fork from here | Native fork with head binding, independent child setup and disposal | Stable successful native head, with the selected reply at that head for message Fork |
| Earlier Fork from here | Native fork with a separately qualified historical point, complete-turn proof and independent child setup and disposal | Exact active selected-turn evidence and the qualified point in the current native session |
| First-message Edit | Native fork advertisement (FS-01.R61), plus R113 original-context replacement through qualified R116 fresh setup | Eligible first sent message and its frozen original start and attachments |
| Later Edit | Native fork advertisement (FS-01.R61), plus qualified conversation-only rewind and complete same-session load read-back | Eligible latest message, its rewind cursor and distinct complete pre-cut and post-cut boundary evidence |

First-message Edit stages a fresh context and does not call fork or rewind. The Edit fork
prerequisite does not require the head Clone route to qualify. Resolve stopped-chat support
against the current Resume selection without waking from a projection read. A saved snapshot
can project support only while its executable/selection binding and qualification match.
Unknown or changed binding withholds the action until Resume establishes current support.
When a previously bound stopped chat no longer matches, give Resume and recheck guidance in
both the affordance and direct refusal. A failed head leaves earlier Fork independently decidable.
Fresh start, Resume, reconnect and full advertisement replacement rebuild the route projection;
withdrawal invalidates stale affordances and publishes the new decisions. Under the lifecycle
claim and turn reservation, recheck source identity, revision and prerequisites at admission and
against the actual executing handshake before a history RPC or first-message candidate commit.
A stopped fork's candidate handshake and a stopped Edit's resumed or staged handshake must
match the route's requirements. Fail closed on a lost binding or withdrawn capability, and
fence late replies by operation, native identity and generation. A pending rewind still owns
recovery if the write capability disappears; only a qualified, equivalent load may decide it.

Record a proved first-Edit allocation in the preparing Edit before further candidate setup.
Keep the native ID, attempt and qualified binding private until the Edit commits. On abort or
restart, dispose of only that allocation under the matching binding using an attempt-scoped
delete. Recovery opens no conversation and sends no replacement. Retain unresolved cleanup
on the Edit transition, fence Resume and Switch while it is pending, and preserve the source
and draft. Recovery must preserve any newer selection it encounters. A successful Edit
decision releases the cleanup obligation atomically with the selection decision.

**Fork boundary and child setup.** Freeze source session, generation, active revision and the
complete prefix under the lifecycle claim plus the same idle admission fence used by input.
Hold the fence across native fork and publication, covering Send, queue drain, mail/wake,
background mutations to native history and lifecycle replacement. For the head route, require
confirmed successful root settlement at the actual native head, including trailing tool results. A later failed or
cancelled root cannot be skipped to select a head. Qualify a provider-bound snapshot or
equivalent native boundary evidence that excludes an unobserved source advance; a local status
sample is insufficient. Refuse when native history can advance beyond the frozen prefix
without detection. For earlier Fork qualify exactly one point format for the route on that
profile: either the following turn's same-session R126 fork cursor or an independently verified
R110 provider message point. Send only that format and never fall back to a plain fork or
another point on refusal.

Require a newly allocated provider child positively attributable to this attempt in the
qualified provider scope, distinct from the source and any existing session. Verify the final
opened child's identity and boundary before publication. Bind boundary proof to the source
native identity, selected root turn and prefix and to the final child. Use versioned native
complete-turn evidence or a qualified complete ordered replay with stable boundary identities,
covering the message, response and tool tail. It must distinguish the selected turn from both
neighbors even when their reply text repeats. A last-reply fingerprint, a returned point alone,
partial replay or an inherited/copied proof without current session attribution is insufficient.
Keep the proof bounded and session/revision scoped alongside R126/TS-02.R72 provenance; legacy
or superseded evidence does not acquire new authority. Replay stays out of the copied Chuck
history. Carry the frozen cwd, directory list and persona using the qualified R116
Antigravity append setup on the fork/final open sequence. Confirm the effective registration
of the child's fresh scoped MCP credentials and read back the requested native model on the
final session. Preserve R117 approvals and frozen awareness/permission policy. Commit the
child's native ID, frozen prefix and lineage before publishing the child or admitting input.

**Fork interruption.** Before sending the fork, record the attempt and its source binding
and cleanup responsibility. An acknowledged child is recorded under that attempt before
further setup. A failure or interruption before publication tears down only the attempt's
process, registration and partial Chuck records through the shared generation-scoped rollback.
Use bounded best-effort native deletion only with proved child identity and matching provider
scope; retain the obligation if disposal is unresolved. A source-ID echo or unproved ID
authorizes no deletion. For a lost fork reply or restart between fork and recording the child,
qualification requires attempt-correlated lookup/disposal or proven non-persistence of an
uncommitted candidate. An uncorrelated native listing cannot prove ownership. Recover the
attempt before allowing a retry that could duplicate the fork. An unresolved attempt has no
published child and reports the pending cleanup or unknown outcome. If publication committed
and the client response was lost, the committed child and its lineage are discoverable on
refresh. Client recovery must not resubmit Clone on transport loss. Keep the route closed if
the provider cannot establish the head, child or interruption contract.

**Later Edit and read-back.** Qualify the actual write as conversation-only, with no file
restore, tool rerun or replacement-session side effect. Prove which replies are definite
no-effect refusals and which success responses confirm the exact cut on the original native
session. A reply that claims a rewind and no effect is uncertain even with a matching
boundary receipt. Other unproved replies, timeouts and process loss are also uncertain. Persist the R127
`rewinding` transition with exact source, selected cursor, and both expected boundaries
before dispatch (TS-02.R69/R72). Require a qualified `session/load` of the same native
conversation to distinguish the full uncut head from the full preceding boundary, with
authoritative replay completeness and positive, session-bound boundary evidence including
the tool tail. Cursor omission and matching reply text are insufficient. Use the existing
R127 recovery owner with this Antigravity classifier. Definite refusal or proved uncut
history aborts with recoverable text. Confirmed cut completes the same durable decision
before transferring the replacement to its ordinary receipt under the original request ID.
Incomplete, conflicting, foreign or failed read-back retains `rewinding` and admits zero
input. Stop leaves reconciliation to Resume; Cancel cannot withdraw a sent rewind. Startup
reconciles chats that were running; stopped chats wait for Resume. Ignore late results from
superseded owners. A lost replacement acknowledgement is delivery uncertainty under
TS-02.R69, with no automatic resend. A fork, replay-free Resume or interactive
`/rewind` cannot qualify this route. Other backends retain R110/R126–R129 behavior.

**R133 (fixture-backed, activation gated) — Generate follow-ups in isolated Antigravity sessions.** Apply TS-15.R1–R2
and TS-16.R7–R8 with the following Antigravity admission and teardown rules.

**Selection and independent route admission.** Freeze the active revision, transcript head,
origin provider session and generation when present, and effective provider/model selection at
attempt admission. Bind each fresh or native qualification receipt to the originating selection
and that route's isolated launch profile: Installed or Bundled, resolved executable identity
(including replacement at the same path), ACP interface/version, profile/config identity,
provider route and account scope, and exact effective provider model ID. Carry the resolved
executable into isolated launch and verify the actual executor matches the binding. A backend ID,
model key, quota selection key or type-only `SidecarRoutes` result cannot authorize execution.
Make route checks independent at selection and in the runtime guard: native uses its own receipt,
and every fresh run, including fallback, requires a fresh receipt. Recheck the exact current
attempt, origin selection and route qualification at each allocation and prompt admission under
the applicable lifecycle/attempt fence. Verify the executing route's account scope and profile
before allocation, and confirm that binding on the allocated session before prompting. Read
back the effective model on that exact session after setup and before prompting (R116).
Missing or mismatched evidence, replacement or receipt withdrawal invalidates the affected
admission. A changed originating selection is stale. Both routes default to unavailable in
production until their own FS-09.A63 receipt qualifies the binding.

**Isolated execution.** Use the TS-15 private sink, scratch working directory and provider-enforced
profile on both routes from allocation onward. Exclude inherited write, shell, dispatch, messaging,
lifecycle and approval authority, hooks, plugins and external MCP. Admit only attributable
read-only tools through the attempt-scoped, revocable `/mcp/sidecar` grant, bounded to the
frozen revision/head under TS-15.R4–R5. Without attributable retrieval, use only a separately
qualified excerpt-only profile with retrieval MCP omitted, or refuse. Treat unattributed or
prohibited calls and permission requests as isolation failures. Persistent Clone, interactive
`/btw`, ordinary approvals and an advertised fork or close do not establish this contract.

**Native boundary.** Use R132's complete-turn boundary evidence, including trailing tool results
and the actual native head or a qualified exact snapshot of it. While the origin is eligible for
native admission, bind the fork to that provider-confirmed boundary and require provider evidence
that the independently owned child contains the entire frozen prefix at that cut before any
formulation prompt. Hold the applicable idle/lifecycle fence through boundary capture and fork
binding, or require an atomic provider compare-and-fork or equivalent snapshot proof. Local
revision, byte head, stopped status, matching reply text and an echoed source ID do not prove
the cut. An unproved cut refuses native execution. Under TS-15.R2, a busy origin or parent append
can admit fresh over the same frozen prefix once any native allocation is settled. Recheck native
head eligibility before prompt and result acceptance. An Edit, rewind, generation replacement
or selection change invalidates the attempt, including any fallback.

**Allocation and disposal ownership.** Extend the TS-15.R8 cleanup ledger for this provider.
Reserve exact local scratch before creating it. Keep the adapter behind a startup gate until
its PID and birth are durable, including adapters started by reconciliation. Distinguish
local-only startup from an allocation that may have reached the provider. Restart cleans up
local-only ownership without provider access, and preserves ledger-owned scratch for
reconciliation.
Before any effect that can allocate (including `session/new` or `session/fork`), atomically
check the current attempt and persist a unique allocation identity for the item, attempt and route,
with the creating binding and source-session exclusion. Admit only a route that proves
non-persistence from allocation through verified teardown even with a lost reply, or one with
allocation-correlated lookup and idempotent disposal under that same creating scope. Persist an
acknowledged temporary ID against the allocation before further setup, only after positive
ownership proof and exclusion of the parent and any other existing session. Bind process/scratch
teardown to the same allocation; verify process birth before signaling. Retain private accounting
without persisting credentials. Never reconstruct deletion authority from today's backend default
or from a returned ID alone.

The running worker owns bounded cleanup until it relinquishes the allocation. Startup interrupts
claimed attempts and the reconciler takes exclusive ownership of owed allocations after the worker
is gone. Settle each allocation durably upon definitive no allocation, verified non-persistence
and resource release, or confirmed disposal of the exact allocation. Negative lookup must exclude
a delayed allocation. Lost replies, source-ID echo, unknown ownership, scope mismatch or failed
disposal keep cleanup owed absent independent settlement proof. Reconciliation uses only the
original binding and never allocates or prompts. If that scope cannot be verified, retain the
obligation and surface the blocker. Settlement is conditional on the allocation identity and
idempotent across a crash after remote disposal but before the ledger update. Commit native
settlement before reserving fresh; an attempt-wide completion must not clear another allocation.
While cleanup is owed, suppress fallback and block item retry at both request and effect
admission, even after supersession. Preserve whether the formulation frame may have been
emitted independently of teardown. An unconfirmed emitted prompt cannot authorize fresh
fallback. A definite pre-prompt refusal can fall back after settlement. A confirmed native
result discarded at the final parent-head fence can continue on fresh under the original
attempt, deadline and frozen prefix, with independent fresh qualification.
Hold the native source's idle turn fence across its final head check and result commit.

**Cancellation and result fencing.** Use TS-15.R9 and TS-16.R7–R8: cancellation, timeout, editing,
resolve or supersession revoke the old attempt's retrieval and delivery authority, while cleanup
continues independently of item state or deletion. A late allocation reply can inform only its
own still-owed cleanup under the creating binding. A late prompt reply cannot authorize
publication, fallback or a new allocation. Validate the terminal outcome, confirmed model and
durable disposal before conditional result commit against the still-open item, current attempt and
frozen origin; record the actual route and provenance. Restart never resumes a claimed request;
explicit retry after settlement creates a new attempt and freezes context again.

The fixture profile uses excerpts with an empty MCP inventory. Its `chuckSidecar` evidence
binds the initialized ACP route to the source session and the active provider route, account and
config. After allocation it binds the exact child and allocation to that same scope. The
allocation-correlated inspect response confirms the effective model after R116 setup, and on
the native route it confirms the live source head and the child's inherited complete cut.
Lookup and disposal settle only the creating allocation, with terminal absence fencing delayed
allocation. The private worker consumes the turn result without registering a chat, a mailbox
or normal hooks and turn-budget effects. Migration 97 preserves the obligation across restart,
and migration 98 records the successful attempt's frozen revision, byte head and effective
selection with the published route. The fixture extension supplies no production qualification.

**R134 (planned) — Support Antigravity chat controls and coordinated work.** Normalize Antigravity
events at the existing ACP boundary. Use existing mappers for validated inbound frames under the
applicable negotiation and session scope. Qualify each optional outbound control independently
with operation-specific proof for the exact selected executable and ACP contract plus a live
advertisement in the executing generation. Enforce both at projection and admission. Replace
capabilities on reconnect and withdraw the operation when either prerequisite ceases to match.
Event parsing supplies no outbound qualification. Reuse form elicitation and attachment bounds,
including the executing session/model's advertised MIME and size limits. Replace provider command
snapshots wholesale. Only offer inline skill syntax demonstrated in a real project task. Keep
thinking ephemeral, durable activities replayable and context usage distinct from quota.

The fixture profile uses a versioned `_meta.chuckChat` contract. Its operation receipts
are host-selected for the launched artifact. The fixture advertises its matching contract
at initialize and can replace its live snapshot in a session-scoped
`_chuck/chatCapabilities` notification. Stop proof covers the AIR root-session address
and terminal task update. Image proof covers the advertised model, MIME types and byte
limit. This profile has no production qualification entry.

Ordinary uploaded files remain available as bounded local references through the
agent's usual file permissions. The existing resource link and text reference
identify the saved local copy. A session with qualified attachment support applies
the executing model's active MIME and byte limits.

For Steer, require proof of the R51 host-owned idle fallback with no provider consumption and
no provider-started successor. An advertisement and the generic non-Codex artifact check are
insufficient. Use the existing Steer consumption receipt. The idle fallback spends the reserved
input once via the host-owned successor. A lost acknowledgement with uncertain consumption
stays with that receipt without automatic replay. Queued Send remains available when Steer is
unqualified or withdrawn.

Preserve normalized child, activity and tool IDs on permissions, diffs and async lifecycle events.
Async activity projection and targeted Stop are independent. Qualify the Stop method, exact
session/task address convention and correlated terminal carrier. Desktop and phone take the
generation from the live projection that offered the action and send it with the normalized
`task_id` and applicable `activity_id`. For Antigravity the TS-03.R44 request requires this
`generation` field. Retain the existing request contract for other providers. At the TS-03.R44 entry
point and runtime dispatch, require that binding and the current registration, qualified
capability, matching live activity and retained running and stoppable eligibility. Check them
under the existing claim or generation fence at the effect boundary (INV §§5/23). Send only on
the captured transport with the admitted address. Refuse missing, stale, unknown, mismatched,
terminal or non-stoppable targets without a provider call. A provider acceptance only starts
the wait. Settle once after the matching generation and activity's terminal event under R64
appends and syncs in the journal. Refusal, an expired wait or an unconfirmed journal write
preserves the last published state and uses the shared failure feedback. Recheck eligibility
on retry. If the provider already reported a terminal state and its commit was unconfirmed,
refuse the retry without another provider call. Discard old-generation updates after replacement.

Serialize the structured file-report request only when the current session still offers it
inside the admitted ACP write slot. When the offer is absent or withdrawn, deliver the ordinary
prompt without requesting a report. Ordinary file references retain their existing behavior.

For tasks, pipelines and rooms, verify the same scoped MCP inventory at launch and wake. Keep
R117 ordinary approvals, the independently authenticated generation-bound HTTP authorization
and the separate host human decision for peer Stop. Any optional single-use exemption requires
the provider-owned server/tool pair in the current registration's inventory. Use durable mail
activation for wake, and the existing task/attempt/generation/turn authority for accepting a task
report. Advance a stage through the accepted result and cleanup gate. Advance a room through
its current owned turn and use the published judge result for room-backed stage settlement.
Commit through the existing owners before replying or releasing effects. On cancellation, exit
or restart, resume owed release from the durable record or apply the existing interruption
transition when the report never committed. A late report, reply or callback from a superseded
owner cannot settle replacement work. Use the shared task release, room cleanup and
generation-scoped registration teardown. Preserve unrelated turns on borrowed agents.
Provider approval and tool output confer no settlement authority. This reuses FS-06.R24–R27,
FS-16.R4/R17/R61, FS-14.R70–R71/R83–R84 and FS-21.R42 (INV §§4/6/15/18/19/23).
Any new transport remains under the separate FS-17 transport gate.

For ordinary task reports on the Antigravity coordinated route, bind strict report admission
to the host-selected authenticated registration for its lifetime, including between assignments.
Borrow only a registration already using strict admission for this route. A compatibility-mode
runtime remains available for its existing work. A tool argument, display title or approval
decision cannot select compatibility mode. Keep TS-10.R31 handle-optional acceptance for
existing standalone report callers outside this route and retain the stage report contract.
Use the shared `report_task_result` tool. Its ordinary report on this route must carry the
existing non-secret `execution_handle` and an additive `execution_turn` argument. Chuck supplies
both in the inline assignment for the admitted turn. Publish neither as usable authority until
the existing assignment confirmation has bound task, attempt, generation and turn. The handle
identifies the start or continuation attempt. The turn distinguishes later turns that retain
the same handle. Tool guidance requires the pair from the originating assignment and keeps it
on those exact report arguments through the ordinary provider approval wait and subsequent MCP
call. A stale report must never be rebuilt with values from the current assignment.

Qualification for this route must demonstrate that the selected executable and ACP/MCP contract
preserve the originating arguments through ordinary approval and send only the approved invocation,
including delayed delivery and deny/cancel controls. If unproved, keep coordinated report support
disabled for the candidate. Continue to use R117 approval without requiring Chuck to identify a
report from a flattened permission name. Approval is independent of the authenticated scoped
caller and supplies no assignment authority.

Resolve the report target from the supplied execution binding under the authenticated agent and
generation. Never infer either missing value from whichever task or turn is current at approval
or MCP arrival. In the shared result transaction, require the exact task with the confirmed
attempt/handle and execution turn, a matching assigned caller and generation, and reportable
state without pending yield/release or closed ownership. Require the same live turn under the
runtime's turn fence through acceptance. Serialize the durable check and commit with owner
transitions at the effect boundary. Reject a missing, mismatched, superseded or already
settled binding before any result, output, release, or dependent write or publication. Use the
existing cancellation, turn-end and generation teardown paths for pending approvals. Reuse the
durable result and cleanup intent for committed reports across a lost reply or restart under R134.

**R135 (planned) — Supervise Antigravity terminal sessions and hooks.** Apply FS-09.R97/A65
through the existing launch, registration, terminal and switch owners.

- **Eligibility.** Use one resolver and verdict with reason for projection and admission. Evaluate
  the selected backend item and composed selection against a receipt binding the resolved
  executable identity (including path, fingerprint, version and Installed/Bundled source),
  platform, applicable model/launch and auth profile semantics, actual driver identity and
  availability/control contract, operation and applicable ACP/native history contract. Resolve
  defaults and saved drivers before evaluation. `/api/backends` and `/api/capabilities` provide
  display inputs through that verdict, with New Agent, Resume and both Switch directions consuming
  the applicable result instead of composing type and installation booleans. Unknown or changed
  evidence refuses. Under the lifecycle claim, revalidate source generation, selected inputs and
  executable/driver proof before source teardown, and bind execution to the checked identities:
  the claim records the admitted operation and selection, and the terminal runtime re-resolves the
  same evidence and refuses any difference before reserving a start. A Switch carries its
  preflight selection through source teardown, and the claim refuses a different current one.
  A substitution detected during start fails the start and follows cutover recovery. Never use a
  different binary, driver, model or history route to make the request succeed. Every start route
  requires the driver/provider's safe Stop and cleanup proof, and each handoff requires its exact
  source restoration route. Loss of admission proof for a new start leaves Stop available for
  an already-owned generation subject to its process proof.

  The desktop backend response projects `terminal_operations` by Antigravity backend item and
  operation (`launch`, `resume`, `chat_to_terminal`, `terminal_to_chat`), with the default
  terminal driver resolved for a new target. Each entry carries `available` and a refusal reason
  when unavailable. `terminal_selections` carries the same verdicts by item, catalog model and
  driver, so New Agent, Resume and Switch read the exact model and saved or selected driver they
  submit. Dashboard agent state carries the saved `terminal_driver`. The capability response includes the per-driver Antigravity qualification
  gate alongside host installation availability. These read-only fields carry no receipt
  evidence or launch secrets. Resume accepts a `driver` override and otherwise reads the driver
  recorded by the last terminal session metadata. Missing metadata on older archives uses xterm.

- **Launch inputs and registration.** Compose a provider-owned interactive profile via the shared
  LaunchSpec resolvers. Use provider-native argv/env for the resolved executable, cwd, approved
  additional roots, model, additive persona and native resume request. The Claude flag builder and
  Claude settings file are not valid Antigravity carriers. Require native readback or validated
  observable evidence for every required effective input and the approved hook delivery mechanism.
  Missing delivery, including additive persona or launch-only hooks, keeps the operation closed.
  Use only per-launch child settings or private temporary Chuck-owned artifacts with scoped access.
  Preserve ambient provider configuration and account selection. Neither preflight nor activation
  edits user/project settings, overrides the account, installs a persistent plugin, or injects
  approval shortcuts. Mint scoped hook credentials before spawn and bind them to the agent,
  generation and expected provider contract. Any authorized coordination registration uses its own
  existing scoped authority and only the approved tools, with the same generation lifetime. Prove
  scope and effective loading before admitting such tools. Preserve mailbox recipient exclusion
  and existing terminal/chat-only boundaries. Redact tokens, private paths and launch secrets from
  public capability/status output and driver-visible identifiers.

- **Startup, identity and status.** Set up a pending startup binding before the child can emit
  hooks. Accept only authenticated, generation-matching startup evidence while pending. Retain at
  most one root identity candidate per startup, bound by the existing hook ingress body limit and
  a bounded startup deadline covering driver handshake and provider evidence. Permit idempotent
  duplicates, reject conflicts and discard the binding on expiry, cancellation or teardown.
  Require a provider-proved root association, with
  `conversationId` parsed as the native ID. A token plus a nonempty ID is insufficient. Join the
  candidate with proved process ownership and effective inputs before committing eligibility to
  publish success. Fresh Launch commits one root ID to the session. Resume and chat-to-terminal
  require effective root ID equal to the requested saved ID. Terminal-to-chat requires an ACP
  restore acknowledgement for the same ID and effective selection before reporting `native_resume`.
  Persist the verified identity with the existing archive owner. Later session events cannot
  replace it. Reject nested, foreign and stale events before any identity, status or budget write.

  The qualified provider event map requires correlated root prompt acceptance, approval wait and
  resolution, and authoritative turn completion/interruption. Feed one stable root turn ID per
  accepted prompt to `terminalTurnID`/`resetTurnBudgetTx` exactly once. Map the proved approval
  signal to `waiting_input`, settle it through terminal input and move back to current-turn status
  on correlated provider evidence. Only a matching end settles the turn and republishes idle.
  `PreInvocation` is model-call evidence and cannot open a turn or reset limits. Process exit comes
  from the driver/process owner and interrupts outstanding state after cleanup, without synthesizing
  a successful turn. Ignore duplicates, obsolete turns and delayed generations. Do not infer
  these boundaries from timing, screen text or a generic launch/Stop hook. If the native contract
  cannot supply the required correlations, keep dependent operations unavailable.

- **Switch.** While the source is live, build a side-effect-free target plan through the same
  composer, including selection, launch inputs, hook/registration prerequisites, driver and native
  history direction. Capture the source's interface, actual driver, frozen provider/model and
  launch inputs, native ID, archive checkpoint and generation. Validate exact restoration as part
  of preflight. Refusal sends no Cancel/Stop, writes no replacement state and creates no target
  registration or process. The exclusive lifecycle claim spans recheck, source teardown, target
  start and any rollback. Commit the target projection only after proof. After a late failure,
  settle target teardown before starting the saved source with a new generation, fresh scoped
  credentials and the exact saved inputs, using the same identity confirmation as a normal start.
  For a chat or terminal source, confirm the same interface, native ID and terminal driver on a
  fresh generation. A different native ID is settled as a failed restore. A target claims
  `native_resume` only when its running conversation is the requested ID; otherwise it is
  stopped and the source restored.
  Return `switch_failed_rolled_back` only after that restore commits. If restore fails, preserve
  the original archive and report the stage and reason. Block competing starts while ownership or
  cleanup is unresolved. Never downgrade to a primer or silently substitute xterm.

- **Cleanup.** Use one idempotent generation-scoped path for Stop, Switch, failed start/Resume,
  failed rollback, shutdown and unsolicited exit. Own the exact view, process-group proof, startup
  and registration artifacts as each is acquired. Reuse the shared driver/bootstrap proof and
  restart reconciliation. Reserve recoverable startup ownership before opening a view. Key that
  reservation by the unique generation machine handle so a crash before a driver reply can resolve
  the exact view. Gate child execution on a durable binding of the view and proved group, for
  every terminal start including ordinary xterm. If that
  write fails, the blocked child exits on refusal, timeout or loss of its host handshake, and the
  reservation remains available to reconcile the view. The binding survives later session
  persistence or `WriteRunning` failure. Revoke hook/MCP admission when retiring the generation,
  release its temporary artifacts and pending status, then use live Stop's identity checks and
  bounded termination for the owned group. Leader exit is not group death. Close only the exact
  owned view and PTY hub; viewer detach does not call teardown. Treat a missing owned view as
  closed only with driver evidence. If process proof, group death or view cleanup is uncertain,
  retain its durable ownership and recovery reason for Stop and reconciliation across restart.
  Dashboard agent state projects that pending `terminal_recovery` with its `phase` (`startup` or
  `switch`) and `reason`. Stop retries the cleanup without opening a generation. A failed fresh
  Launch that leaves cleanup pending names its agent in `details.agent_id`. A Resume reservation
  carries the committed archive snapshot; the archive stays authoritative until the running row
  commits, and every cleanup path restores it, index first and then the transcript record, before
  any pending view cleanup, so reindex does not adopt candidate metadata. If the applied identity
  write fails after the running row commits, the start is stopped and the prior archive restored.
  The bootstrap holds a close-on-exec confirmation channel through exec, so admission completes
  only after the CLI replaced it; a failed exec fails the start.
  Do not signal reused PIDs or close a replacement view. Clear ownership and publish terminal
  status only after cleanup is proved. Remove a failed fresh launch's partial archive under
  FS-01.R28 after confirmed stop, and preserve any preexisting history and committed native ID.
  Reconcile partial writes idempotently before admitting a retry. A late callback can neither
  retire a replacement generation nor affect another agent. Keep xterm's single-reader bounded
  PTY hub. External drivers use their native views and the R102 ownership contract.

**R136 — Connect native Antigravity configuration.** Apply TS-07.R20–R24 through the
existing federation manager and the shared ACP start path. The reader allowlist starts with user
`~/.gemini/antigravity-cli/settings.json`, user `~/.gemini/config/{hooks,mcp_config}.json`, project
`.agents/{hooks,mcp_config}.json`, and metadata for the documented `rules/` and `skills/` layouts
under the approved `.gemini/config/` and `.agents/` directories. Scope detection may check the
presence of relevant unsupported discovery entries at allowlisted locations without reading or
following them. Provider-specific precedence needs evidence for the exact ACP route and field.
The personal settings file is the only native model-setting input in this reader allowlist.
Trusted workspace customizations may affect native startup within the approved scope. A model-like
key in a workspace customization file does not supply a model override. Compare conflicting
personal/workspace customizations for each supported precedence claim, including the personal-only
case, before reporting the winning layer.

Before registration or Switch teardown, prove that the selected executable and actual composed
child inputs can deliver the admitted setup within its approved boundary. Do not qualify a route
from discovery, `--help`, an interactive trust decision from another surface, or a successful RPC
envelope. A native declaration of `chuck-messaging` blocks the bound start with `409 source_conflict`
unless exact generation-scoped registration identity equivalence is proved. In the qualified case,
register it once. Keep R116's prompt, working directory, additional directories and scoped MCP
contract, R117's ordinary approval policy and provider-owned sign-in. This extension does not
enable any other Antigravity operation.

For explicit or override models, apply the resolved provider ID with R116's session-scoped
configuration and fresh readback. For inheritance, send no model selection at executable or ACP
startup and require a fresh effective model ID from the correlated `session/new` or `session/load`
result or a qualified readback of that same session. The native settings
[`model` field](https://antigravity.google/schemas/v1/settings.json) stores a display label.
For a nonempty configured label, require a unique match to an available provider ID from
qualified label-to-ID evidence for the executing ACP route, version and account. The
observed ID must equal that match. A Chuck catalog alias or the child's current ID alone
supplies no label mapping. Missing evidence, ambiguous or unavailable labels, and a fallback
to a different model refuse with a bounded `source_invalid` reason. Refuse in preflight
when known there, or before admission when proof requires the candidate's session.
Only an absent field or the schema's empty string is unset. Accept a freshly reported
provider default for a fresh inherited selection in that case. On ordinary continuation,
require the observed ID to equal the frozen ID even if `session/load` reverts to a different
provider default. Missing or mismatched readback refuses before publishing a successful start or
dispatching any first turn, including automated turns. Tear down a failed candidate through the
existing generation owner and use the existing Switch rollback when teardown already occurred.
No host config operation writes native source files. Provider startup can have its own effects.
The FS-09.A66 receipt must establish whether the tested route preserves the original setup files,
including any startup normalization. A route that writes those files does not qualify.

**R137 (planned) — Offer an explicit bundled Antigravity runtime.** Use one `providerexec` selection
and child-admission path across readiness/probes, `chuck auth` checks and login, model refresh and
import, qualified usage, ACP and terminal, including Launch, Resume and both Switch directions.
Apply TS-06.R38 before offering Bundled or starting a Bundled child. Resolve from the physical
running release root and ignore Installed overrides in this mode. Bind results and readiness to
the selected executable identity. Carry that identity through lifecycle preflight to actual exec,
including terminal driver handoff, and recheck it before releasing execution. Installed rechecks
the launcher's resolved path and bytes and refuses a mismatch with the executable-changed error;
it keeps its own updater. Switch preflights
both target and exact source restoration before touching the live generation. A late target failure
uses the existing rollback with the frozen source identity. If restoration cannot prove that
identity, preserve the archive and expose the recovery failure. Continue to apply every existing
operation receipt, capability and lifecycle guard (INV §6).

Apply the qualified Bundled updater suppression after all process, profile, backend, model and
driver environment layers, including for probes and sign-in. Pass it only to the Bundled child
and its descendants. Establish background and explicit native update behavior for the exact target,
version, build and executable digest before enabling. The provider's documented
`AGY_CLI_DISABLE_AUTO_UPDATE=true` is a candidate. Review pinned documentation and available static
evidence, then obtain a separately authorized, bounded run of the exact packaged candidate in a
disposable macOS tree and isolated provider home. Demonstrate that an update is offered and the
background path is exercised with suppression off in a sacrificial copy, then exercise it with the
final Bundled environment. Exercise explicit update from every reachable native entry point,
including commands inside an interactive terminal and any exposed chat/ACP command path. Prove the
provider and any update helper cannot install or activate a different executable for the managed
invocation under the real write protection in TS-06.R38. Disabling a Chuck button, a reported
success or failure, and an unchanged digest without a proven update opportunity cannot establish
this behavior. Record the tested argv or native command, effective updater setting, protected
targets, attempted effects and before/after identity. Unknown behavior or a route that can replace
or redirect the runtime keeps Bundled unavailable for that artifact. Native update failures in
Bundled mode direct the operator to Chuck update. Installed keeps its own environment and updater.

Separately qualify packaged Installed and Bundled against provider-owned sign-in and native setup
in both switch directions, using an isolated signed-in home and workspace. Check auth/home and
session compatibility for each supported operation, including applicable Launch and Resume route
receipts. Keep credentials, provider files and raw auth output out of archives and receipts.

**R138 (planned) — Keep Antigravity opt-in readable by preceding catalogs.** Keep `backends.json`
at schema 2. At the storage boundary only, encode the explicit Bundled choice in the same backend
row as `env.CHUCK_ANTIGRAVITY_BUNDLE_SELECTION` with value `v1:<backend-id>` and omit that row's
`provider_mode` (or persist `installed`). The preceding release validates the row as Installed and
round-trips backend `env` on Settings saves. The marker contains only catalog metadata. Legacy
Settings can show it under Backend env and legacy children may receive it as an inert variable.
Qualification must confirm that it has no native effect. New readers project it as Bundled only
for its exact Antigravity backend ID and type, strip it from public env fields and all child
environments, and ignore ambient or model values as selection authority. Requests use the existing
`provider_mode` field. Ordinary env edits cannot set the marker in a supporting release. An invalid
marker on an Antigravity row gives a repair for that row, with the catalog still readable. Explicit
Installed clears it. A marker copied to another ID cannot opt that backend in.

Commit the marker and the catalog in one atomic config write using the existing catalog admission,
lock and version check. Derive Settings/API, CLI and runtime choices through the same decode.
Unrelated edits, refresh/import and binding writes preserve the stored choice, including unavailable
or unreadable choices. For an existing Antigravity row, omission in a save retains the saved choice.
An explicit Installed save, deletion or conversion to a different backend type in a supporting
release removes the marker in the same write. A legacy deletion drops the row and its marker. A
legacy edit of the marker itself is an edit of compatibility data. Disclose its purpose in the
rollback guidance. App update and rollback leave the catalog file alone. Failed validation or
pre-commit writes retain the prior catalog. If commit durability is uncertain after rename,
re-read and reconcile the actual catalog before acknowledging success or retry, with no credential
probe or provider start based on an uncommitted selection.

Provider references for qualification include [ACP sessions](https://antigravity.google/docs/ide/extensions/acp/),
[quota](https://antigravity.google/docs/cli/commands/usage/),
[side questions](https://antigravity.google/docs/commands/btw/),
[native settings](https://antigravity.google/docs/settings/), [hooks](https://antigravity.google/docs/hooks/?tab=cli)
and [version history](https://antigravity.google/docs/changelog/?tab=cli).

### Provider decisions and prompt evidence

**R139 (planned) — Isolate provider decisions by operation.** Keep `backend.For`,
`BackendAdapter` and `backend.Support` as the source of static adapter facts. Extend through
small optional capabilities like `DirArgsProvider` where the inputs belong to the adapter.
Keep ACP-specific policy with the runtime when it needs runtime wire types. Bind each
operation's policy at one lookup by resolved adapter type. Use concrete functions or narrow
consumer interfaces, with no reverse dependency from backend to runtime or runtime to server.
Keep the common protocol path and explicit unsupported cases. Do not add a second provider
registry, runtime plugins or mandatory stubs for unrelated capabilities.

Static support, executable qualification, live negotiated offers and confirmed effective
values have different lifetimes. Pass the evidence required for the specific operation and
selection. Never cache a session's offer by backend type or export a provider's private proof
as a general capability. Preserve current unknown, refusal and fallback cases. On each migration
remove the corresponding provider branches in shared callers. If callers still need to repeat
the decision, revise that boundary before extending it.

**R140 (planned) — Interpret prompt evidence without settling a turn.** Share a deterministic
interpretation of bounded failure updates and terminal evidence between chat (including
activations), isolated quota checks and sidecar prompts. Give each a named entry point for
its own precedence and result requirements. At the existing synchronization point use the
caller's scoped evidence, including negotiated support where required, the current failure,
decoded result failure, provider reason from `promptOutcome`, RPC evidence, captured arrival
times, rate-limit observation, process zone and applicable cancellation fact. Preserve the
caller's filtering of replay, wrong session, child and stale execution data. Keep source-bound
Antigravity failure text redacted on updates and results before it can enter a transcript.
Supply time explicitly, including the existing fallback for unstamped errors.

Return the selected failure, recovery, refusal and reset evidence needed by that caller.
For chat, retain the selected failure as the evidence for subsequent frames and derive
terminal quota from it at settlement, with the negotiated and provider gates applied there.
Keep transport, synchronization, snapshot reads, logging, mutation and effects outside this
calculation. TS-01.R42 alone resolves and decodes the chat turn outcome. Keep its raw-reason
guard, accepted Cancel precedence and existing settlement claim, receipt and exit ordering.
Keep the queued command's clean-result check separate from ending the enclosing turn.
Checks and sidecars produce their own operation results without a chat turn. Preserve these
distinctions in addition to R86 and R105.

| Evidence | Chat and activation | Isolated check | Sidecar prompt |
|---|---|---|---|
| Same failure ID | Newer update or equal/newer result replaces current. Preserve first observation for an equal result revision. | Same comparisons, but quota can replace non-quota even on an equal update or older revision. Keep result observation on replacement. | Same replacement rules as check. |
| Different ID | Quota can displace non-quota. | Same | Same |
| Clean `end_turn` without result failure or RPC error | Clear recovered stream evidence unless cancelled. | Clear recovered evidence. Require a nonempty tool-free reply for readiness. | Clear recovered evidence. Require a nonempty reply and enforce tool isolation. |
| Recognized quota RPC with a retained non-quota failure | Retained failure suppresses RPC quota. | Retained failure suppresses RPC quota. | RPC quota independently suffices. A forbidden tool attempt takes precedence. |

For example, with AIR negotiated and no cancellation, a revision 2 non-quota error update
followed by `end_turn` with revision 1 quota for the same ID fails chat without quota.
A revision 2 warning instead preserves ordinary completion. Both isolated paths select quota
in either case absent other failure gates. These are compatibility inputs, with no claim
about production frequency. Changing precedence requires a separate decision.

**R141 (planned) — Separate refusal, reset and subscription evidence.** Keep one bounded AIR
decoder. Isolate the Claude and Codex RPC carriers (R105), reset conventions (R96, R107)
and subscription window decoders (R109, R111) independently. Reuse shared shape, clock and
window validation. Preserve Claude structured/text agreement checks, Codex text rules,
intervention, provenance and ambiguous or unknown resets. Decode display windows separately
from applicability to the interrupted model. Preserve scope isolation, stale observations and
the latest applicable exhausted reset. Antigravity's passive projection and qualification
remain separate under R131. Generic failure support cannot qualify its quota carrier.

The runtime still controls read negotiation, coalescing, timeouts and refresh. Only after
chat quota classification without a reset or intervention may settlement consult the existing
scoped snapshot under R111, counting that read against the turn refresh. Keep pre-admission
reads, check allowance, holds, continuation and notices with existing recovery policy.

**R142 (planned) — Provide startup decisions to the shared opener.** Consume the existing
resolved selection and operation purpose under TS-01.R40 with the negotiated evidence
required by R22, R71, R101, R116, R121 and R130. Factor common session fields once and keep
provider differences in parameter construction, required capabilities, read-back and safe stage-specific
errors. Interpret Load refusals using the resolved adapter's setup policy. Preserve Claude
metadata, Codex append versus process overlay, OpenCode environment
and qualified model, and Antigravity append, directory arguments and model confirmation.
Retain omitted versus empty fields, native ID handling, permission and registration requirements
and the existing New, Load and Fork distinctions. No provider policy opens a second session,
publishes a candidate, retries with weaker settings or owns process cleanup.

**R143 (planned) — Separate isolated operation requirements from execution.** Apply R97
and TS-15.R1–R10 through distinct check and sidecar policies. Share only identical isolation,
configuration and disposal decisions. Preserve frozen routing, exact model and tier checks,
Claude nonpersistent close, Codex title confirmation where required and delete-as-archive.
Require the applicable disposal capability to be advertised as an object before allocating
a temporary session. Other advertised capabilities do not substitute for that offer.
Check the Codex ephemeral fork offer and proof independently of read-only mode
confirmation and ordinary fork support.
Keep R133's Antigravity allocation, proof and fallback rules private to that route.
Preserve unsupported selections and failure reasons. The existing operation owner records
the exact temporary session, enforces deadlines, cancellation and disposal, reports cleanup
debt and revalidates the origin before fallback or publication as today. A failed cleanup
cannot turn a probe into readiness or authorize fresh fallback.

**R144 (planned) — Keep history and desktop eligibility specific to each action.** Isolate
provider history offers and proof checks for head clone, earlier fork, first Edit, rewind
and read-back (R110, R126–R129, R132). Keep native identity, completion, cursor and legacy
requirements distinct. Preserve load replay suppression, current-session invalidation and
refusal on insufficient proof. Lifecycle still owns replacement and recovery.

For desktop Launch, Resume and Switch, expose the existing facts through the same catalog
and preflight responses. Keep `backend_support`, model declarations and host availability
distinct from `terminal.Eligibility` for Antigravity (R135). Preserve `terminal_operations`
and exact `terminal_selections` lookup by item, model, effective driver and direction.
Check source restoration independently of target eligibility. Keep server admission and
runtime revalidation authoritative. A pure desktop lookup over the existing schema helpers
returns available, unavailable or unverified with the existing reason for the selection
under FS-09.R60–R63 and FS-09.R97. TS-08 owns interactions. Preserve current defaults,
retry, clearing and plain chat access. No new wire fields, browser qualification rules,
phone actions or live provider grants.

**R145 (planned) — Prove parity at each migrated caller.** Enumerate registered types from
`backend.Types()` and require explicit coverage of support and refusal per migrated operation.
Use independently reviewed expectations and pinned producer frames or source-backed examples
under R54. Exercise pure decisions without a process and replay representative cases through
the real caller with fake ACP, including stale, missing and malformed evidence. Compare
outgoing fields, effective values, errors, events, receipts, read counts, disposal and absent
effects as applicable. For R140 cover both updates and results, equal and reordered revisions,
competing IDs, accepted Cancel, unknown reasons, tool attempts, and quota RPC precedence.
Inject distinctive AIR failure IDs and text into a source-bound Antigravity chat. Assert fixed
feedback and absence of those markers from live events, retained history and diagnostics.
For R144 compare actual catalog responses, preflight and desktop choices, including a valid
target with an unrestorable source. Check that a changed provider fixture needs no edits to
unrelated dispatchers. Check the qualified Antigravity head and cursor fork wire for the
frozen prompt append, missing top-level directories and the route's history proof. Keep
the existing signed-in and packaged gates separate.

**R146 (implemented 2026-12-26) — Keep async Codex questions with the live chat.** For FS-03.R142,
amend R118–R120 only for an exact async marker on a verified R120 Codex session,
root interactive turn and known current session. Exclude managed tasks, pipelines,
rooms, children and replay. Keep R119 refusal elsewhere. Validate the complete
nonsecret Codex choice/text form under R118 bounds before admission. Refuse unknown
or secret shapes without forwarding any content. Limit each session to 16 outstanding
async forms, refuse overflow visibly under R119 without evicting a question.

One RPC owns one card. In the async branch only, normalize Codex user_note links
from property `_meta.codex.questionId` to a unique choice key and expose that key
as `note_for`. Reject malformed links and secret markers. Apply R125 constraints
and allow the pinned optional fields, including the Air custom-answer markers on
linked notes. Require a selection or nonblank free text
across the card (422 before claim). Pair notes by key, omit unanswered groups and
resolve the whole RPC once. Include a real generated multi-question schema in tests.

Keep the request and cancellation binding in the session generation under the existing
agent lock, keyed by opaque R118 question ID and originating turn. Use a separate
collection from turn.pending so completion, waiting status and timers cannot consume it.
Publish only after journal commit, rechecking liveness. No expiry, keep-awake lease,
permission bypass, turn reservation or queue hold while awaiting input. Normal settlement
moves open forms to idle. Invalidate them at the next accepted turn, failed settlement,
Cancel, Stop, session loss or replacement. Match provider withdrawal by request and
generation. On closure settle a still-live RPC once via R119's side-effect-free error
path (withdrawal uses RPC cancellation), including Skip and publication failure.
Do no I/O under the lock. Restart folds orphaned open requests as cancelled.

The bundled Codex 2.13.0 AsyncQuestionElicitations.answer can start idle work on accept
and steers on decline/cancel. It gives Chuck no injection receipt. Therefore deliver
answers through Chuck's existing input path and close the form RPC without model
feedback. Never also send ACP accept. Encode validated selections, notes and text
as bounded JSON question/answer pairs with a fixed answer label in a plain user
message. Use normalized field labels and selected values only, no privileged context,
raw metadata or synthetic native IDs. Do not interpret commands, mentions or attachments.
Prove the resulting answer is understood in live Codex before release.

Validate before claiming. Serialize claim with other senders and check generation,
turn, question and requested mode again at admission. Bind one input receipt to the
question before dispatch. Persist the question ID as nullable indexed provenance
on the existing input receipt (legacy rows remain ordinary). Allow only one unresolved
or delivered attempt per question. Exclude these receipts at both listing and claim
from prompt recovery, including exact-ID attachment recovery, queue promotion and
quota resend. Keep refused attempts terminal in the receipt ledger. Only a fresh
card submission can retry a proven refusal. For active answers reuse R120 steering with promptRequired
but disable automatic prompt fallback and queue promotion for this input. Only injected
confirms delivery. Codex 2.13.0 chooses its native target when its session steering
queue dequeues, so promptRequired alone only protects the idle case.

**Active answer dispatch and successor admission.** The session generation owns a
dispatch reservation keyed by provider session, originating turn, question and input
receipt. Acquire it under the same lock as turn admission. Keep it separate from the
ordinary Steer fallback reservation and turn completion. Once claimed, a bounded
generation-owned operation owns the write and response. An HTTP disconnect
detaches the waiter. Under the transport write slot, persist possible dispatch
and the session reuse fence, then recheck the exact claim, live question,
generation and active turn under the admission lock. This final check commits
dispatch against turn completion and close, before any byte is written and with
no I/O under the agent lock. A normal finish that wins before this check produces
a proven refusal and reopens the card in idle mode if still current. A crash after
the durable write but before the frame is conservatively possible dispatch.
Allow the originating turn to finish after dispatch,
but fence every path that could create a successor on that native session, including
direct prompts, fallback Steer, queue promotion and automatic continuations. Keep
accepted queued input in its existing owner while admission is fenced. Qualification
must also establish that the adapter cannot start a successor outside this gate while
an active answer is pending.

Release the reservation on a proven pre-write refusal, or after the matching
adapter response proves the request has finished and cannot execute later. Settle
the receipt and card before giving the gate back to normal admission. Completion,
an HTTP timeout, Cancel, transport closure and loss of the RPC waiter do not prove
peer settlement. Bound the worker from claim through peer settlement to 30 seconds,
including both write-slot and adapter-queue waits. On partial or ambiguous write,
transport loss or deadline without proof of drain, retain the fence and retire the
generation via existing bounded Stop teardown (INV §4). Stop and shutdown can take
over teardown immediately without waiting for the answer RPC. Cancel may end the
turn but cannot clear the fence or promote a successor. Make the pending dispatch
and any recovery-required state visible through the existing receipt and agent
status paths. Preserve a confirmed delivery, otherwise settle possible dispatch as
unknown. Never replay it.

Keep the durable session reuse fence on the originating receipt until drain or
retirement is proved, including when the answer outcome is already unknown. Bind
it to the adapter generation and its recorded process identity plus the underlying
native session identity in its provider scope. Receipt pruning and running-row
reconciliation must preserve the fence and its ownership evidence. Choose either
settlement or retirement under the same generation claim when a reply races the
deadline or Stop. Teardown ends the admission fence only after verified retirement
of the adapter and any app-server work that could still use the native session.
A local transport close, a Stop return alone or a different Chuck generation is
insufficient. On incomplete retirement
keep admission refused with an actionable Stop/recovery result; use the existing
bounded teardown retry. Before a restart, Load, or other replacement reuses that
native session, use the durable possible-dispatch receipt to require the same
retirement proof. If proof is unavailable, refuse reuse of that session; an
independently authorized fresh session with a distinct native identity remains
available after lifecycle teardown. Late replies cannot change the settled receipt
or operate on a replacement. No answer content moves into a replacement input.

On proven non-consumption reopen if still current, recompute mode
after settlement and require fresh consent for idle work. Idle answers require an
atomic ordinary prompt reservation against the same idle predecessor, including quota,
queue and permission checks. Supersede sibling forms only on actual new-turn admission.
Never redirect an active answer onto a successor. A concurrent close wins before
dispatch or defers to the claimed receipt after dispatch. On ambiguous loss, including
restart during dispatch, project delivery unknown without retry. Reconcile from the
existing durable input receipt before folding orphan requests. The idle prompt's final
write check arbitrates closure against the exact dispatch claim. A proven refusal at
that boundary leaves sibling cards open and the receipt unavailable for recovery.
A confirmed receipt wins over later cancellation. Use the journal outcome across
transcript page boundaries before treating a request as orphaned. Keep the outcome
projection bounded by the retained page. Bind the idle prompt event to its question
and receipt so chat shows the answer on the card. Resolve that binding from the
receipt for older events that lack question provenance.

**R147 (implemented 2026-12-26) — Project live question actions and target notifications.** For
FS-03.R142–R143 extend TS-03.R97, TS-08.R183 and TS-13.R33. Async requests alone
carry `delivery:"async"` and omit expires_at. Missing delivery remains blocking.
Live pending rows add `answer_mode:"steer"|"follow_up"` for async. Refresh pending
actions on settlement, reconnect and navigation even outside the loaded page. Disable
actions while stale or claimed. On the same guarded question POST require matching
answer_mode for async answers only. The CLI defaults to steer and requires
`--start-follow-up` for follow_up. Skip needs no mode. Preserve R97 validation and
limits. Return 409 with current mode or terminal outcome on conflict, 422 on invalid
input, and a retryable refusal only on proven non-dispatch. Extend question_resolved
with superseded and delivery_unknown outcomes. Unknown delivery returns an explicit
non-success with that outcome, no automatic resend. Retain R129 redaction throughout.

Use the existing question_required event plus opaque question_id for both modes.
Async notifications carry the delivery marker so they leave unrelated wait alerts in place.
Publish from the committed request through the shared bus payload builder. Preserve
its name-only title and blank detail, never copying fields or answers to notifications.
Derive the Questions count and navigation list from authoritative pending rows.
Deduplicate by agent and question across publication and reconnect. Replace only
the corresponding generic wait. Clear by resolution or authoritative absence,
never solely by agent state. Use three times NotificationCenter's shared normal
duration, a separate dismiss button and a keyboard-operable name CTA. Navigate by
agent and question ID, load the matching card or its outcome, and retain composer
drafts. Reuse QuestionCard on desktop and phone with live mode labels, preserve
fields across mode changes and require a new activation, including when a touch
release clicks a replacement button at the same coordinates. Include async in Needs you
and existing privacy-filtered push, without forced pane opening or waiting status.
Test FS-03.A111–A112 with race barriers, pinned adapter fixtures and real clients.

### Installed provider execution

**R148 (planned) — One executable selection per start.** For FS-09.R102–R104, retain
providerexec's installed resolver, path precedence and existing profile rules. Remove bundle
branches including Antigravity marker projection, digest plumbing specific to bundled execution,
and bundled auth, error and fallback paths. Preserve installed Antigravity identity checks.
Accept omitted or installed mode in existing catalogs. Remove the selector from writes and
responses, reject bundled input through ordinary validation before mutation. Keep runtime
origin, effective desktop path, version and check time. Remove bundle_available, bundled source,
bundle_unavailable and bundled_provider_unavailable across Go, schemas and recovery links.
Retain remote redaction and typed missing, invalid and incompatible errors under R76.

Resolve before spawning, including auth, probe, quota, follow-up, terminal, fork and resume
where applicable. Pass the selected absolute launcher via CLAUDE_CODE_EXECUTABLE or CODEX_PATH
to the pinned adapter after composing environment layers. Never fall through to SDK discovery
or an adapter's private CLI. Keep installed-only agy lookup separate. An invalid override
fails at its own layer. Preserve the running child's selection until replacement. This
supersedes bundle paths in R72–R77, R119–R122 and R137–R138. No new driver or durable state.

**R149 (planned) — Check provider-dependent operations at their existing boundaries.**
Apply R77 and FS-09.R105 across the current pinned stack. Use live configuration options and
readback for model, effort and Fast. Enforce required permission, protocol and session checks
before work. Preserve typed incompatibility through launch, resume, wake and automatic work
before any fresh-session fallback. Keep existing input ownership and settlement on refusal.
Do not retry ambiguous submissions. Unknown diagnostics stay bounded and unclassified.

For each optional operation use the session's negotiated evidence or a verified feature-specific
guard under R77. Do not equate static ACP metadata with downstream support. Where the operation
itself is the first reliable check, expose only a truthful attempt when safe, handle a definitive
unsupported reply at that boundary and suppress further attempts for that live session.
Without safe evidence or a safe attempt, withhold the action. Use existing capability projections
and enforce the same refusal server-side. Separate permission denial, busy, timeout and quota
from unsupported operations. Scope negative evidence to the live owner, discard on replacement
and ignore stale callbacks. Re-evaluate on next start. No global version registry or poller.

Audit anchors in the v0.32.0 packaged adapters for FS-09.A72:

- Claude ACP 0.115.1 with SDK 0.3.337 uses claude-cli.js for explicit executable selection
  and initialize delivery. MCP over stdin requires 2.1.326 and settings over stdin 2.1.328.
  Preserve runtime/chat.go's recognized old-CLI rejection and model-specific minimum handling.
  Strip upstream advice to unset the path for a bundled copy. Do not impose that startup
  requirement on terminal or login. Verify v1 steering delivery and SDK fork separately.
- Codex ACP 2.13.0 starts app-server using CODEX_PATH. Its CLI helper can resolve
  @openai/codex when unset. Exercise with that package absent. Cover turn/steer, thread/fork,
  item/tool/requestUserInput, account/rateLimits/read and native resume independently.
  An adapter dependency version supplies no CLI minimum. Verify required approval and question
  routes before claiming them. Preserve existing cancellation and refusal behavior.
  The pinned Codex steering patch maps the app-server's structured `turn/steer`
  method-not-found refusal to an ACP method-not-found refusal, even if the
  original turn ended while the adapter waited. Chuck withdraws Steer for that
  process and session while preserving ordinary Send. Other provider refusals
  or uncertain replies retain their existing settlement and capability rules.
  The Codex background Stop patch preserves the app-server's structured
  method-not-found reply for `thread/backgroundTerminals/terminate`.
  Chuck withdraws targeted Stop for that process and session while retaining
  task reports. Carry the bounded installed Codex refusal reason in the ACP
  reply, the live capability projection and the 422 response. Provide update
  and next-start guidance while the affected session owns the running tasks.
  A fresh handshake reevaluates Stop. A refusal with any other code leaves
  the capability intact.
- Exercise both adapters' static steering claims against refusing providers. Check background
  control replies, native child evidence and file reports independently. Missing observations
  stay unavailable. Recheck these anchors against the actual lock and applied patches on change.

### Antigravity model discovery before chat

**R150 (implemented, signed-in acceptance owed) — Qualify the listing independently of login.**
Use R130's saved selection and readiness for FS-09.R106–R108. Reuse `providerexec.AntigravityModels`,
the refresh deadline, probe slots and bounded child cleanup. Under the same selected
executable and composed environment, require successful top-level help offering the
`models` command and successful command-specific help identifying `agy models`.
Accept help on either stream with separate line boundaries. Distinguish failed,
truncated, generic or unrecognized help from a recognized flags list lacking JSON.
Only the latter permits plain `agy models`. A wrapped flag description does not
end the flags section or declare a flag. An advertised standalone `--json` selects
`agy models --json` and the existing object with a non-null `models` array of ID
records. A chosen command's failure or invalid result ends discovery. Never downgrade
on errors, parse diagnostic prose, call usage for IDs or infer support from version.

Require exit zero, complete stdout up to 64 KiB, valid UTF-8 and at most 256 records
before deduplication. Discard listing stderr even when it contains plausible IDs.
For plain output require one or more rows, LF or CRLF, optional final newline.
Each row has exactly one tab separating the unmodified ID and a nonblank display
name without control characters. Reject blank rows, headers, escape sequences,
extra columns, malformed rows and conflicting names for one ID. Reject a recognized
help or diagnostic listing even on exit zero. The format is empirical. Qualify against
captured agy 1.6.5 stdout, help and failure samples before enabling it. An arbitrary
diagnostic indistinguishable from a valid row cannot be ruled out by syntax alone.
For both formats require every ID to match `agyModelID`, sort and deduplicate exact IDs.
Discard labels. Reject the entire result on any violation. Record request, backend,
model key, selected format, count and bounded outcome per INV §22 without raw streams,
credentials or environment. Re-evaluate the format on each import.

**R151 (planned) — Qualify pre-session ACP separately.** The
[ACP session options standard](https://agentclientprotocol.com/announcements/session-options-stabilized)
defines v1 `sessionCapabilities.options` and `session/options`.
[Google's model picker](https://antigravity.google/docs/ide/extensions/acp/) establishes
session choices, not pre-session support. The isolated local agy 1.5.20 initialization
did not advertise options. Test 1.6.5 and current installed builds independently in a
disposable signed-in environment. Capture version, platform, advertisement, redacted
model-option values versus CLI IDs and evidence for scope, cleanup and absence of
session creation, prompts, workspace hooks or writes to user configuration. Use no
user project. Do not send an unadvertised request. Never open a throwaway chat.

Only prefer ACP over R150 on a qualified build and interface with live advertisement
and equivalent saved account and environment. Until proven safe even to initialize,
use CLI directly. Reuse the bounded ACP transport with no tools or project context,
the same overall deadline and guaranteed child teardown. Require a complete model
select option with provider values, including grouped choices, under R150's ID,
byte and count limits. Ignore labels and unrelated options. Missing support before
the read selects R150. A refused, ambiguous or incomplete read fails closed. Keep
CLI delivery independent of this gate. No change to R121 or chat launch and readback.

**R152 (implemented) — Confirm Antigravity's split model selection.** For FS-09.R109
extend only R116's exact model comparison. Keep sending the complete ID. Accept
literal equality or a fresh, unambiguous `session/set_config_option` reply with
nonempty `model` and `thought_level` values whose exact hyphen join is the requested
ID. Accept split levels low, medium, high and xhigh as evidenced by installed agy.
Check the wire fields before normalizing the advertisement. Repeated selection
fields or conflicting aliases invalidate the reply.
Never infer a level from prior options or strip a suffix to accept family alone.
Keep the actual option map for subsequent controls and the complete selected ID
for restoration. Retain connected-source qualification and all other provider rules.

## 3. Interfaces & data shapes

R97's internal check operation accepts a sanitized frozen provider selection (backend type,
resolved executable/source, authentication/profile environment and model/effort/service tier),
the recovery chain/episode/attempt identity for correlation, a cancellation context and an
`onSessionCreated(sessionID)` persistence callback. Work instructions, hook-registration args,
MCP credentials, additional work roots and original provider session id are excluded from the
operation's session/prompt input. The original identity is server-side attribution only. Charge
the check before calling the operation; invoke and successfully commit `onSessionCreated` before
any probe prompt, including its local rename. A stale callback refuses further effects and routes
through exact-session cleanup. This is one provider-specific runtime helper for the two existing
backend types, not a new public provider interface or a patch to the upstream adapters.

Return only a typed `ready|quota|unsupported|failed|timeout` outcome, optional R96 normalized reset
evidence, and bounded cleanup status/session reference. `ready` requires the fixed model reply
and completed error-free prompt plus successful disposal; it is not returned before cleanup or
after an uncorroborated configuration/model fallback. `quota` requires the same independent terminal
failure classification as ordinary turns. Unrecognized output is inconclusive/failed, never ready.
The helper negotiates supported session methods/options, applies the selected model through the
same configuration helper as normal sessions, and chooses Claude non-persistent close versus
Codex explicit-name/delete/archive using R97's pinned profiles. Verify method/option support and
effective configuration; unsupported installed profiles return unsupported rather than guessed
flags or a different auth path. Cleanup outcomes are independent of model outcomes so a successful
reply with failed cleanup still holds. No raw reply or diagnostic data is part of this result's
durable/public contract. FS-01.A34 verifies these callbacks at the actual ACP frame boundary.

- ACP: JSON-RPC messages over newline-delimited child stdin/stdout; adapter determines exact
  `session/new`, `session/load`, prompt, cancel, and permission option shapes. The Codex prompt
  overlay is process configuration (`CODEX_CONFIG`), not an ACP metadata extension.
- Resume session ownership: a successful `session/load` keeps the *requested* session id
  authoritative. An adapter may echo a fresh `sessionId` (which then wins) or, like the pinned
  `codex-acp`, return an empty result — an empty result is success, not failure. Resume mints via
  `session/new` only when there is no prior session id; a `session/load` error fails Resume/wake
  visibly and never abandons native history for a fresh session (FS-01.R10). Treating an empty load success as a
  failure once dropped the resumed conversation entirely (INV §11, the mock had returned a
  non-contract new-id shape).
- Hook: `POST /api/hook` with a bearer/scoped token; accepted status vocabulary is the FS-02 state
  set plus tracking events.
- MCP: streamable HTTP at `/mcp`; tools accept only their documented arguments and return
  product-safe text/structured content. Pipeline tools use the same transport/token and add
  no agent-callable start operation. **Paused replacement:** R32–R40 may supersede this internal-only
  interface only after FS-17.R20 passes; provider-owned MCP remains unchanged.
- Direct actions (planned; blocked): a reviewed narrowly scoped transport behind the packaged
  `chuck action <action> --input -` client; exact schemas are projected locally from the action
  registry by `chuck action describe <action>`.
- Terminal WebSocket: binary/text terminal bytes plus JSON resize control frames.
- Effort delivery: no new ACP method. The model-suffix mechanism reuses the existing `model` key in
  `session/new`/`session/load`; the post-session mechanism uses the adapter's documented session
  configuration-option request with the option id it publishes for effort; the argv mechanism adds
  one flag to the existing terminal command. `internal/backend` stays free of process/runtime
  imports: the adapter contributes a delivery mode plus its identifier/flag, never an RPC call.
- Native-auth readiness: no new HTTP shape; `PUT /api/backends` continues to return the existing
  per-backend `{status:"ok"|"failed"|"skipped", detail?}` result after provider-specific probing.
- Available commands (R24): ACP `session/update` payload
  `{sessionUpdate:"available_commands_update",availableCommands:[...]}` becomes a bounded live
  runtime snapshot; TS-03.R24 is its only HTTP projection and invocation remains an ordinary text
  `session/prompt` block.
- Context usage (R25): Claude's `usage_update` payload
  `{sessionUpdate:"usage_update",used:<tokens>,size:<context-window>}` becomes the live
  `context_pct`; prompt-result token accounting is not interpreted as a percentage.
- Session notices (R80): initialize adds `clientCapabilities.session.notices` in the pinned
  schema's shape; the `notice` `session/update` (`severity`, `title`, optional `description`)
  becomes a durable `notice` transcript event `{severity:"info"|"warning", title, description?}`.
- Activation bridge (R27): one code-owned text block in `session/prompt`; no ACP/MCP notification
  is treated as inference initiation, and message content stays behind `check_messages`.
- Context links (R28): token-scoped MCP tools over the existing streamable HTTP server; source
  content appears only in an explicit `read_context_link` result, never in ACP prompt/resource
  blocks, tool-list metadata, activation, mail, or SSE.

## 4. Invariants

- **INV §2:** the codex `CODEX_HOME` is composed once and shared by launch, resume, and switch, never
  re-derived per path, so a resumed session never opens a different store (R20).
- **INV §4:** registration and teardown are symmetric, generation-scoped, and old-before-new.
- **INV §6:** a new runtime/backend joins persistence, LaunchSpec, status, messaging, teardown, and
  capability contracts before it is advertised.
- **INV §9:** process/cancel/readiness operations have real deadlines and terminate their resources.
- **INV §12:** the packaged `codex-acp` honoring of a non-default `CODEX_HOME`, refreshed setup
  assets, and resume against that home are version-variant external-CLI behaviors gated by
  credentialed acceptance (R21).
- **R12 — Boundary redaction.** Raw provider errors, stderr, tool inputs, and hook/MCP payloads are
  sanitized before logging or returning over HTTP; diagnostic value must not expose secrets.
- **R40 (planned) — Direct-action boundaries inherit R12.** Raw action input, credential, private
  envelope, transport diagnostics, and client stderr are sanitized before logging or returning; stdout
  remains the single structured result channel.
- **R16 — Auth probes cannot become command execution.** Provider id and argv are selected
  exclusively from the shared fixed metadata; request fields, backend names, models, environment
  values, and provider output cannot add an executable or argument. Probe processes receive no
  stdin, are cancelled on deadline/shutdown, and never become agent/session/runtime records.
- **INV §5/§11/§15:** activation turn ownership is claimed once, fake ACP asserts the same
  `session/prompt` contract as the pinned adapters, and the kind-owned durable attempt/start plus
  local turn state is committed before the provider frame is written (R27).

## 5. Deviations & open decisions

- **Agent questions shipped 2026-12-02 without two verified R118 items.** Refusal-fallback
  model recording was implemented 2026-12-03 against the pinned adapter's
  `syncModelAfterExternalSwitch` shape and fake ACP, but the pinned provider's real fallback
  report is unverified. The pinned Codex `default_mode_request_user_input` precondition has
  not been verified against a live adapter. Both credentialed checks are in
  ACCEPTANCE-GATES.md.

- **History/control split shipped 2026-10-20 (ASW-1, R100):** `SetHistoryPublisher` carries committed history and
  `SetEventSink(func(Observation))` carries control with its commit outcome. Room capture fails its
  exact attempt on any uncommitted source of the turn through the existing fail/hold path; a hold
  write that also fails leaves the attempt running, which restart recovery (`RecoverThinkTanks`)
  fences and holds.

- R90–R91 were approved 2026-10-12 and implemented 2026-10-13. Pinned and authenticated live
  receipts verify native image input, copied-file reads and attachment Steer on Claude ACP 0.85.1
  with Claude CLI 2.1.286, and Codex ACP 2.1.1 with Codex CLI 0.159.3. Arbitrary-file ACP
  embedded resources remain non-portable, so uploaded copies use baseline resource links and
  explicit normal file-tool reads. Runtime tests cover negotiated capability gates, image ordering,
  typed per-image failures and bounded frame fanout; live receipts are separate from those
  fake-peer checks.

- **Quota-reset ACP gap (checked 2026-10-10):** R86–R88 use verified typed terminal failure and
  applicable Claude live reset metadata. Codex ACP 2.1.1 privately receives
  `account/rateLimits/updated`/`read` but does not forward typed reset windows over ACP. The operator
  requested preparation as TBD and an ACP wishlist when absent; this change adds no Codex reset
  patch, authenticated side client or terminal-text date parser. Codex quota indication is supported;
  timed continuation stays unscheduled unless a future verified ACP surface supplies an applicable
  reset. Claude's partial change event is not a complete account bootstrap and may omit the reset
  on a first-request limit; unknown stays unknown. Full 5-hour/weekly subscription reads are
  separately prepared under FS-09.R80–R81 and the ACP Wait-list in `docs/ideas.md`.

- **Mail delivery extension specified:** R53, TS-01.R31–R33 and TS-02.R34 implement FS-06.R30–R36
  and replace R27's mandatory payload-free
  mail instruction with bounded direct message content. The existing `send_message` and
  `check_messages` tools remain; deferred send requests no model turn. Exact delivery/read/budget
  transactions and tool payload additions are defined above. No mail design decision remains open.
  The separate planned
  direct-action migration must not reintroduce a mandatory mailbox-fetch prompt when it ships.

- **Pipeline replacement:** TS-10.R31/R34 replace R17's standalone stage-result tool and R29's
  no-query exclusion when shipped. Stage reports use `report_task_result` with the current execution
  handle; generic task list/read/repair/wait operations use the existing scoped MCP server and
  activation/lifecycle seams. The direct-action migration remains independently blocked and is not
  a dependency. Update registration, result classification, runtime knowledge and contract tests
  together; task waiting does not require a new ACP method.

- HTTP-only MCP registration is shipped; a stdio proxy exists only as a possible compatibility
  response if a pinned CLI rejects HTTP. It must proxy to the same in-process authority.
- **Planned supersession:** R32–R40 replace the preceding internal-MCP transport clauses only after
  FS-17.R20 passes and the migration ships. Until then internal MCP remains the released path. The
  unreleased comparison period is test scaffolding, not a product mode; no stdio proxy or released
  fallback survives the cutover.
- **Transport watch (2026-10-05):** neither pinned nor latest adapter offers a direct transport
  under FS-17.R20. Claude 0.85.1 advertises MCP `{http, sse}` and Codex 2.1.1
  `{acp:false, http:true, sse:false}`. ACP's MCP-over-ACP server type (`type:"acp"`) is the
  candidate to watch: it stays unstable, and `@agentclientprotocol/sdk` 1.7.0 replaced its
  `mcp/connect`/`mcp/disconnect` connection model with stateless `mcp/message` calls. It would carry
  Chuck's existing MCP actions over each agent's stdio connection rather than replace them, so any
  adoption returns to design review with that goal change made explicit.
- Terminal agents are intentionally non-messageable until an interactive-CLI MCP path is verified.
- OpenCode executable overrides are honored by credential checks but not consistently by
  launch; missing/old CLI diagnostics are also incomplete. These are tracked product gaps.
- Codex session isolation (R20/R21) does not migrate `codex-acp` sessions already written into the
  user's personal home before the change ships; they stay there, may no longer native-resume through
  Chuck, and the user may archive them with the native `codex archive` command. Whether the
  packaged CLI honors the isolated profile is confirmed only by the credentialed A7 gate.

## 6. Traceability

- Antigravity CLI model discovery (R150): `internal/backend/providerexec/antigravity.go`
  and `TestAntigravitySetupRefresh` in `internal/server/antigravity_setup_test.go`, including
  the agy 1.6.5 Issue #13 excerpt, failure fixtures, and exact command assertions.
- R146–R147, FS-03.A111–A112. Extend `internal/runtime/question.go`,
  `chat.go`, `internal/bus/bus.go`, the existing question route, CLI and shared
  QuestionCard, notification store and NotificationCenter. Extend
  `scripts/release/test-codex-async-question-contract.mjs` for both delivery branches.
  Exercise the bundled adapter's actual steering queue with a stub app-server and
  the host admission gate. Hold the first ordinary Steer, disconnect its waiter,
  queue the answer for A behind it and disconnect the answer waiter. Finish A and
  make successor admission eligible before releasing the first Steer. Verify that
  B waits until the answer drains, inspect native turn IDs and answer content, and
  prove that disabling the gate reproduces delivery to B. Also hold the answer
  before its first byte, and exercise Stop, drain timeout, teardown refusal and
  restart with a durable possibly dispatched receipt. Verify zero automatic replay
  and that confirmed retirement permits unrelated work to proceed.

- ACP/runtime: `internal/runtime/chat.go`, `transport.go`, `event.go`, `permission.go`.
- Available commands (R24): decode in `internal/runtime/acpmap.go`, replace-only snapshot on
  the live `agentState`, registry read projection, and fake-ACP new/load/replacement regressions.
- Load replay gate (R50): the `loadReplay` claim on `agentState`, held across `session/load` in
  `ChatRuntime.Resume` and read in `ChatRuntime.onNotification`; fake-ACP `FAKEACP_LOAD_HISTORY`
  replay and `TestResumeSuppressesProviderHistoryReplay`.
- Context usage (R25): `decodeContextUsage`, `ChatRuntime.onNotification`,
  `ChatRuntime.republishContextPct`, `TestContextUsageFromRealClaudeAdapterShapes`, and
  `TestUsageUpdateRepublishesContextPctMidTurn`.
- Activation bridge (R27): pinned ACP SDK schema and adapter handler registration under
  `scripts/release/node_modules/@agentclientprotocol/`; runtime prompt capture and fake-ACP
  turn-count tests.
- Adapters: `internal/backend/adapter.go`; credential checks in `internal/backend/credcheck`;
  official Claude session metadata and Codex `CODEX_CONFIG` prompt delivery are pinned by runtime
  parameter/environment tests.
- **Steering lifecycle (R49/R51):** `_session/steering` handling in
  `internal/runtime/chat.go`, adapter capability and response mapping in `internal/runtime/acpmap.go`,
  and the fake ACP steering scenarios prove active injection, no-consumption idle fallback, and
  rejection of detached `startedNewTurn` as a host completion contract.
- Codex isolated profile (R20/R21): final `CODEX_HOME` composition in
  `internal/server/{launch,resume,switch}.go` via `composeEnv`, one-way profile refresh under
  `internal/config`, applied in `internal/runtime/chat.go` spawn; Chuck's own home read stays in
  `internal/server/config_sources.go` and `internal/config/codexmodels.go`.
- Hooks: `internal/hooks`, `internal/server/hook.go`, registration in `launch.go`.
- MCP: `internal/messaging/messaging.go`, `tools.go`, `internal/server/messaging_registration.go`.
- Direct actions (planned): the provider-neutral registry in `internal/messaging`, private adapter
  and generation registration in `internal/server`, packaged client in `internal/cli`, and shared
  lifecycle composition in launch/resume/switch/activation paths.
- Context tools (R28): registration/handlers in `internal/messaging`, the shared service in
  `internal/contextref`, the `internal/transcript` event projection/skipped-record diagnostic, and
  token-bound fake-ACP coverage named by FS-15.A2–A7.
- Terminal: `internal/runtime/terminal`, `internal/server/terminal.go`.
- Provider selection (R71/R75): the resolver in `internal/backend/providerexec`, its launch layer
  and typed errors in `internal/server/provider_runtime.go`, readiness in `internal/backend/credcheck`
  and sign-in target selection in `internal/cli/auth.go`; pinned by
  `TestProviderSelectionReachesEveryLifecycleComposer`, `TestMissingProviderFailsBeforeSideEffects`,
  `TestClaudeProberUsesTheSelectedExecutable` and `TestSelectAuthTarget`. Recovery (R76):
  `ProviderTooOldError`/`withProviderGuidance` in `internal/runtime/chat.go`, the resume
  `session/load` escape, and phone redaction `remoteProviderErrorFilter`; pinned by
  `TestModelRejectionReportsAnOutdatedSelectedClaude`,
  `TestResumeProviderIncompatibilityDoesNotReplaceTheSession` and
  `TestRemoteProviderErrorsRedactPaths`. Observation/refresh (R72/R73): `ProbeVersion` in
  `internal/backend/providerexec/probe.go`, `config.RefreshBackendModels`, and
  `internal/server/provider_refresh.go`; pinned by `TestProbeVersionIsBounded` and the
  `TestRefreshProvider*` tests.
- Provider-feature audit (R77, 2026-10-04, claude-agent-acp 0.75.1 / codex-acp 1.12.0): model,
  effort and fast use each session's live option list plus the typed too-old rejection; fork is
  Codex `thread/fork` or the Claude SDK's own transcript copy, both failing with an error; Codex
  steer is `turn/steer` and background stop is an adapter request, both surfacing refusal; file
  reports are fail-open `unavailable`; native subagents only appear when the CLI emits them. Both
  adapters advertise steering, fork and subagents statically. No verified provider minimum exists
  for Claude steering (a stream-injected user message), so no version guard is added; its behavior
  on a non-bundled CLI is covered by the TS-06.R31 smoke. No actionable dependency was found.
- Regression anchors: `TestLaunchPromptPermissionFlow`, `TestTakePendingSingleWinner`,
  `TestCrashTearsDownAgentRegistration`, `TestLaunchArgvHonorsComposedSpec`,
  `TestTerminalDriverUnavailableRejected`.
- Planned shared-skill discovery and provider-neutral path delivery: TS-11.R1–R5; planned local
  tool-description cleanup with unchanged schemas/results: TS-11.R7.
- Managed ACP refresh (R119–R122): `scripts/release/assemble.sh` with the rebased
  `scripts/release/patches/*` and their `test-*.mjs` contracts, including
  `test-codex-steering-contract.mjs` (R120) and `test-codex-async-question-contract.mjs` (R119);
  `internal/runtime/initial_config.go` and `codexAppendDelivery` in `chat.go` (R121);
  `nativeSubagentSessions` in `capabilities.go`, the async refusal in `question.go`, multi-version
  `forkPointAdapters` in `fork.go` (R122). Anchors: `TestRefreshedManagedAdaptersNegotiateExistingSurfaces`
  (captured `testdata/acp-init` fixtures), `TestInitialSessionOptionsSkipOnlyConfirmedValues`,
  `TestCodexManagedFreshStartAppendsSystemPrompt`, `TestAsyncQuestionRefusedWithError`,
  `TestOutdatedClaudeExecutableIsIncompatible`, `TestForkAffordanceReasons`.
