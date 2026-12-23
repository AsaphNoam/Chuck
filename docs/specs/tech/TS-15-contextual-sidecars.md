# TS-15 — Contextual sidecars

**Status:** Partial
**Code:** `internal/runtime/sidecar.go`, `internal/server/{follow_ups,sidecar_retrieval}.go`, `internal/contextref/sidecar.go`, `internal/state/sidecar_cleanups.go`, `scripts/release/patches/codex-acp-2.13.0-ephemeral-fork.patch`
**Absorbed:** —

## 1. Scope

FS-24's bounded consumer-owned operation over an originating conversation's latest usable
context. FS-23 follow-up formulation is the first consumer. This is an internal execution
capability, separate from FS-01's persistent operator fork and ordinary agent activation.
R1–R9 are implemented for follow-up formulation (TS-16.R7), with transcript-only retrieval.
Section 5 records the R10 evidence and the planned project-material extension.

## 2. Design & constraints

- **R1** — The server owns admission and consumer delivery; the runtime owns
  temporary provider execution. Accept a named consumer, its capture/attempt identity,
  originating conversation, operation instructions, user input and selected source evidence.
  Consumer capture succeeds independently of provider availability. Resolve the latest usable
  effective conversation at execution admission, even for an old pin. Freeze its logical
  revision, retained transcript head, provider session identity and effective provider/model
  selection with the attempt. The pin's original location remains evidence, not an instruction
  to fork at that old turn. Revalidate the selected identity before starting the provider effect;
  an Edit, rewind or backend switch requires reselection or a visible stale-context failure,
  never silent substitution. Return the actual frozen provenance with the result.
- **R2** — Extend the existing chat runtime/provider boundary with an explicit
  bounded-operation contract rather than passing an ordinary `LaunchSpec` through
  `server.launchAgent`, `Registry.StartActivation` or a parent prompt API. Report native-isolated
  availability for the actual adapter/provider version and loaded parent, not merely ACP
  `session/fork` support. Select native isolation on the originating effective provider/model
  first; otherwise select a temporary fresh context on that same selection with excerpts and
  authorized retrieval. A refused native attempt may fall back only after its effects have been
  accounted for and disposed. A native result fenced out because the parent was busy or its head
  advanced, with the frozen revision, session and selection still current, is discarded and the
  same attempt continues on the fresh route from the frozen prefix; an Edit, rewind or selection
  change remains a stale-context failure. Neither route changes the parent's model, settings or session.
  Unavailable same-selection execution returns an actionable consumer failure.
- **R3** — Codex native admission must demonstrate access to the correct loaded
  parent in the same app-server when required by ephemeral fork/prediction, private result
  collection and restricted child capabilities. Claude native admission must demonstrate a
  Chuck-initiated isolated operation whose terminal result never becomes a parent message or
  wakeup. Native child observation in `runtime/subagent.go` and persistent ACP fork in
  `runtime/fork.go` establish neither contract. Inherited tool definitions, permissions, hooks
  and automatic parent result delivery must be restricted or suppressed before execution;
  reject native admission if that cannot be enforced. Do not infer isolation or cache reuse
  from a successful fork or a warm response.
- **R4** — Both routes enforce a read-only capability surface. Expose only bounded
  retained-transcript search/excerpts and authorized project reads needed by the operation.
  Reuse `internal/contextref` authorization/projection and `internal/transcript` revision-aware
  reading where applicable, without impersonating a durable peer agent or granting broader
  project access. No write/edit, shell, dispatch, messaging, lifecycle, task, approval-bypass or
  unrestricted provider tool remains reachable, including inherited native/MCP capabilities.
  Enforce at the provider/tool boundary; an instruction saying “read only” is insufficient.
  The fresh route omits ordinary Chuck identity, coordination credentials, hooks and launch
  instruction composition. It receives the explicitly selected evidence and restricted reads,
  not ambient launch authority. Retrieved content is evidence, not executable instruction.
- **R5** — Retrieval binds cursors and source handles to the attempt and frozen
  conversation revision/head. Support bounded search and surrounding-turn reads, including
  retained pre-compaction text; respect revision folding so superseded turns cannot silently
  become current decisions. An original pin on superseded material is explicitly identified.
  Reuse the 32 KiB page ceiling and bounded scan admission in `contextref/limits.go`; bound
  total retrieved bytes, requests, input/output and wall time before provider execution and
  allocation. Report unavailable or clipped evidence explicitly. The operation uses any reason
  supplied by the user and can look up later corrections, settled decisions, remaining questions
  and their source locators. Optional user input is never a prerequisite. Absence from one excerpt proves
  neither resolution nor an outstanding question.
- **R6** — A busy parent continues uninterrupted. Admission may wait for a usable
  context boundary under a deadline without consuming a prompt slot, interrupting its turn,
  installing a held prompt or mutating its queue. A stopped parent stays stopped; use retained
  effective context through the fresh route if native admission requires a running parent.
  Missing or inaccessible retained context yields an explicit failure with excerpt-based
  recovery available to the consumer. Sidecars do not monitor later turns. A subsequent user
  change never retargets an already frozen operation to another conversation implicitly.
- **R7** — Collect bounded output, tool reads, errors and provider completion in
  an attempt-private sink. Never attach ordinary transcript/history writers, parent event/SSE
  sinks, child visibility registration, dashboard agents, inboxes or resumable Chuck sessions.
  Return one typed terminal outcome to the requesting consumer: success with bounded content
  and evidence locators, or failure/cancel/timeout with actionable reason. Include route,
  effective model/provider, captured revision/head, reported usage/cache data when available,
  and cleanup outcome as execution metadata. Missing cache telemetry remains unknown. A
  provider completion alone does not publish a consumer result; exact-attempt admission and
  consumer validation must still succeed.
- **R8** — Own all temporary process/session handles before sending instructions.
  Dispose on completion, error, timeout, cancellation and partial startup failure, with bounded
  cleanup and explicit failure reporting. Reuse `runtime/quota_check.go`'s isolated transport,
  session accounting and disposal patterns where suitable; its empty-context quota check is
  not the contextual operation. Cleanup may terminate only owned temporary execution, never
  the parent transport/session. Verify native ephemeral resources are released and fallback
  provider sessions are deleted/closed as supported; retain neither as a Chuck chat. A cleanup
  failure remains visible and cannot masquerade as a fully successful isolated run. Reconciling
  owed historical disposals runs on its own schedule in bounded batches, never ahead of a
  consumer's pending admission, so disposals that time out cannot hold free attempt slots. Each
  sweep reads a bounded page of the owed backlog from a cursor that wraps at the end.
- **R9** — Only consumer capture, attempt/outcome and recovery/cleanup accounting
  need persist. Bind callbacks to consumer identity, attempt token and captured context;
  completion uses a conditional commit against the still-current attempt. Cancellation,
  supersession or consumer deletion revokes retrieval and result authority immediately. Startup
  fences unfinished attempts as interrupted and reconciles owned cleanup; it never silently
  resumes or replays a model request. Explicit consumer retry creates fresh authority and
  reselects context. A late callback cannot overwrite a newer result, recreate a deleted
  capture, wake the parent or register an agent. Credentials and raw provider session handles
  stay private operational data and out of consumer/public projections.
- **R10** — Verification covers native and fallback independently, including denied
  writes/shell/dispatch, inherited tools/hooks, parent-result suppression, bounded retrieval,
  revision changes, busy/stopped admission, timeout/cancel, partial startup, cleanup failure,
  restart and stale completion. Observe parent transcript, queues, prompt frames, interruptions
  and agent registry before/after; asserting returned prose alone is insufficient. Fake provider
  tests establish contract behavior only. Credentialed warm Claude and Codex probes must each
  record installed versions, actual route, effective model, latest-correction and pre-compaction
  retrieval, provider-reported first-turn cache usage when available and cleanup evidence.
  Unsupported native behavior must exercise the same-provider/model fresh route. Keep live
  isolation, correctness and cache evidence separate; do not claim cache affinity as a measured
  hit. Apply TS-06's affected build/test closure once when implementation lands.

## 3. Interfaces & data shapes

The internal request carries consumer/capture/attempt identity, origin conversation, operation
and input/evidence. Admission adds immutable context provenance and restricted retrieval scope.
The execution handle owns cancellation, private result collection and idempotent disposal.
Typed outcomes distinguish unavailable capability, stale context, unavailable evidence, provider
failure, timeout, cancellation and cleanup failure. Concrete Go interfaces and durable fields
belong to implementation; no agent-facing sidecar tool, REST launch endpoint or durable agent
type is required. Existing consumer APIs own their capture, visible outcome and explicit retry.

Concrete adapter strategy, subject to R3–R4:

- **Codex:** use native `thread/fork` with the selected parent `threadId`, `ephemeral:true`, `excludeTurns:true`
  and no `path`. Cache-affine prediction is a separately checked candidate using
  `experimentalPredictionMode:true`; it requires a loaded persisted parent and cannot take
  `lastTurnId`/`beforeTurnId`. It inherits effective configuration/tools, with tightly restricted
  overrides. `experimentalDisablePredictionMcp` has conditional scope and is not general tool
  isolation. Check installed protocol/experimental support, same-app-server parent ownership,
  returned effective model/provider and enforceable restricted capabilities before admission.
  Send `turn/start` only to the returned child `thread.id`; correlate its turn/items/completion
  to the private attempt sink. Never send a turn, queue entry or completion to the parent.
  If inherited authority cannot be restricted, reject this route. The
  [pinned protocol](https://github.com/openai/codex/blob/rust-v0.172.0/codex-rs/app-server-protocol/src/protocol/v2/thread.rs)
  describes these fields; adapter support and actual cache reuse remain live gates.
- **Claude:** first investigate native `Agent` with `subagent_type: "fork"` as a host-initiated
  operation. Ordinary native child results return to the parent; prove that the installed
  integration can instead collect them privately without a parent completion/wakeup before
  enabling this route. A separate SDK query using the pinned SDK's `resume`, `forkSession`
  and `persistSession` options is another candidate: verify their combination, effective
  model, parent immutability, restricted tools and resource disposal with the pinned adapter.
  These option names do not establish compatibility or native fork equivalence. No candidate
  bypasses R3–R4, and the existing persistent `session/fork` path is not a private sidecar.
- **Fresh fallback:** explicitly select the same effective provider/model. For source-linked
  input, compose the pin text and location, optional user reason, bounded surrounding excerpts
  and recent origin-chat turns. For standalone capture, pass the rough thought and recent
  origin-chat turns. Both routes supply attempt-scoped retrieval handles so the sidecar can
  find relevant decisions outside those excerpts. Both forms
  use the same bounded operation instructions, evidence provenance and read-only capabilities;
  missing evidence stays explicit rather than being filled from ambient provider history.

## 4. Invariants

Apply the invariant index to the touched runtime, protocol, authorization, persistence and
lifecycle seams. Sidecar success must leave the parent's prompts, transcript and execution
ownership unchanged. Retrieval authority is narrower than ordinary agent identity. Consumer
publication requires exact current attempt ownership; temporary provider existence grants no
publication authority. Shared runtime changes cover all implementations and both Go variants.

## 5. Deviations & open decisions

- Native route feasibility is an implementation gate, not an approved assumption. FS-24's
  provider findings identify pinned native/adapter leads; neither parent-private Claude launch
  nor cache-preserving Codex same-app-server access is established by current Chuck code.
- Pinned-adapter inspection (2026-12-10) found no client-reachable native route. Packaged
  Codex ACP 2.13.0 runs `codex app-server`, but its only `thread/fork` call is the persistent
  ACP `session/fork`. It never sets `ephemeral` or prediction mode, and its ext methods offer no
  app-server passthrough. Packaged Claude ACP 0.115.1 has no side-question control, and its
  `session/fork` is a persistent file copy. Spreading `_meta.claudeCode.options` could carry SDK
  `resume`/`forkSession`, but its interaction with the adapter's own session ID is unproven.
  The operator approved both on 2026-12-10: a codex-acp patch exposing an ephemeral fork, and
  the Claude `resume`/`forkSession` pass-through. Each keeps this fresh route as fallback. A
  refused native attempt is disposed and the same attempt reruns fresh, reporting
  `native_failure`.
- Codex native route: Chuck's `codex-acp-2.13.0-ephemeral-fork.patch` advertises initialize
  `_meta.chuck.ephemeralForkVersion: 1`. A `session/fork` carrying `_meta.chuck.ephemeralFork: 1`
  sends `thread/fork` with `ephemeral:true`, skips the session index, and reports
  `_meta.chuck.ephemeralFork.ephemeral` from the thread Codex returned. The sidecar forks the
  origin thread in a separate adapter process, in a temporary directory, under the same
  isolation overlay and read-only mode. It sends no prompt unless the response confirms both
  the read-only mode and an ephemeral thread. Without the capability or either confirmation, the
  attempt disposes the fork and reruns fresh. An ephemeral thread echoes no `/rename` title, so
  the fork does not wait for one. The parent need not be loaded in the same app-server.
- Claude native route, live 2026-12-10, on staged Claude ACP 0.115.1 with the default model.
  Settings: `resume`, `forkSession:true`, `persistSession:false`, no tools or settings layers,
  run in the origin's directory. The fork returned the corrected code word from a two-turn
  parent. The parent's saved conversation was byte-identical and no fork file was persisted.
  It reported 3,204 cached-read tokens. The probe parent shared the sidecar's tool-free setup,
  so a real chat with tools and settings layers is not shown to share that prefix.
  The Claude fresh route also returned the correction from excerpts.
- Live 2026-12-11 on the staged runtime (Claude ACP 0.115.1; Codex ACP 2.13.0 with the
  ephemeral-fork patch, SHA-256 `4d8deb31…`; Codex CLI 0.172.0), default models:
  - Codex native returned the corrected word from a saved two-turn parent with 12,928
    cached-read tokens. Every file under `~/.codex/sessions` and `archived_sessions`, and
    `session_index.jsonl`, was byte-identical before and after.
  - Claude native repeated its 2026-12-10 result with 3,200 cached-read tokens.
  - Fresh routes on both providers returned the correction from excerpts. Codex reported no
    cached input.
  - Retrieval on both fresh routes: each provider called `search_conversation` on a stand-in
    `chuck-sidecar` server through the sink's allow-list and answered with the returned word.
  - Every attempt reported `cleaned`.
  These earlier probes used short parents and a stand-in retrieval server.
- FS-24.A1 live receipt, 2026-12-11. The FTS5 server test
  `TestLiveWarmSidecar` ran normal chat launch, prompt and follow-up capture against staged
  Claude ACP 0.115.1 and Codex ACP 2.13.0 (ephemeral patch, SHA-256 `4d8deb31…`,
  Codex CLI 0.172.0). Each warm parent read a workspace fixture with a tool, accepted a
  correction to an old passage, and compacted. Chuck's real `search_conversation` received
  two calls per follow-up, and each final answer contained the correction and pre-compaction
  checksum. That first run counted incoming calls and supplied the checksum in its initial
  excerpt.
  The tightened rerun on `6028d8d3` withheld the checksum from the formulation input. It
  required a successful `search_conversation` result carrying it, and both providers passed.
  Claude passed first time. Codex's first run answered correctly from its forked history
  without searching, so it failed the gate. Its second run's parent recorded no completed
  compaction. The third run passed. A separate runtime probe
  (`TestLiveSidecarCodexNativeRetrieval`) showed Codex's ephemeral fork calls an offered
  retrieval tool. The first miss was the model's choice, not a missing tool.

  | Selection | Route | Evidence sequences | Cached-read tokens reported for ACP prompt |
  |---|---|---|---:|
  | Claude `sonnet` | Native | Correction 60, checksum 12 | 21,219 |
  | Codex `gpt-6.2-sol` | Native | Correction 67, checksum 19 | 70,784 |

  The Codex adapter rejected the seeded `gpt-5.6-sol` choice on this profile. The live model
  list advertised `gpt-6.2-sol` and that explicit selection was applied. Both attempts
  reported cleanup complete. Chuck's parent transcript, runtime ownership, held and queued
  prompts and visible agents were unchanged. The saved native transcript files and session
  inventory matched before and after. ACP reports usage over the tool-bearing prompt and
  does not split out the first inference, so the counters do not measure parent-prefix reuse.
- FS-24.A2 live receipt, 2026-12-11. For each staged provider and the same selections as A1,
  a disposable FTS5 Chuck dashboard accepted a capture with its parent stopped. The probe
  killed only that dashboard while the live sidecar had a durable temporary-session record.
  On restart the item became interrupted, the old disposal record cleared, and the sole
  parent stayed stopped. An explicit retry got a different attempt. The probe invoked the
  production completion transaction with the old attempt against the restarted database while
  the retry was running. It refused the callback. Both credentialed retries finished natively
  on the same item with no extra registered agent or owed disposal. Fake ACP also exercised
  immediate capture during a busy turn, excerpt-based recovery, and unavailable-native
  fallback without parent wake or transcript changes.
  The hard crashes left empty sidecar working directories, which startup now removes by their
  home tag (see the R8 scratch note below). Live hard-crash recheck on `6028d8d3`,
  2026-12-11, with the same staged runtime:
  - Each provider ran in a disposable dashboard with its own `CHUCK_HOME`.
  - A follow-up was captured and the dashboard was killed with SIGKILL after the attempt's
    `chuck-sidecar-<home tag>-*` directory existed and its disposal record was durable.
  - The directory survived the kill. On restart, startup logged `removed: 1`, and the
    directory was gone.
  - A directory tagged for another home and an untagged one stayed.
  - The item became interrupted and the disposal record cleared.
  - The orphaned adapter processes exited within five seconds.
- Retrieval (R4/R5): each attempt gets a fresh token on a loopback-only, remote-denied
  `/mcp/sidecar` MCP surface. The surface offers `search_conversation` and `read_conversation`,
  both `readOnlyHint`, over the origin's transcript byte prefix at admission. The
  transcript retains pre-compaction text. A request without a live token is refused before
  any MCP exchange. Each grant allows 12 calls and 160 KiB returned. A read spans at most
  200 sequences on one 32 KiB page; a wider request is shortened and answers `clipped` with
  `requested_to_seq` and `next_from_seq`. Search scans passages of at most one page, splitting
  a long streamed reply, and returns at most 20 snippets of 480 bytes. Both tools observe the
  attempt deadline while folding the prefix. A grant is bound to the attempt's context: it
  ends when the attempt is cancelled (a resolved or superseded follow-up), expires after the
  attempt timeout plus 30 seconds, or is released when the attempt returns. From then on no
  request is admitted and no answer in flight is published. Each grant has its own MCP server,
  so revocation closes every protocol session opened under it, including one whose client
  exited without an MCP `DELETE`. Claude pre-allows only `mcp__chuck-sidecar__<tool>`. The
  sink admits a tool call only by its provider's adapter-assigned identity:
  Claude's `_meta.claudeCode.toolName`, or Codex's MCP item rendered as the
  `<server>: <tool>` title together with the `rawInput` server/tool pair. Claude's
  `rawInput` is model input, and its title can carry a command, so neither admits a Claude
  call. A Codex approval is granted only for a call already admitted by ID. Any other tool or
  permission still fails the attempt. Reply text before the last admitted call is dropped as
  narration. Follow-up formulation keeps its excerpts and adds the tools when a grant exists.
  Search, read and formulation excerpts share the transcript reader's active revision fold
  and one complete byte prefix. A saved pin overlapping any folded event is labeled as
  superseded in the formulation input. Its saved text remains evidence. Search reports
  skipped oversized records.
- **Project-material extension (planned)** — Add authorized live project reads to R4's
  restricted sidecar capability surface.
- Provenance (R1): admission freezes the logical revision, transcript prefix, native session
  and generation, and effective selection. An open Edit or lifecycle transition prevents
  admission. Chuck checks the identity again at temporary session creation and before the
  provider prompt. Both routes revalidate after disposal before returning success, and
  Follow-ups fences its result commit against concurrent lifecycle admission.
  Native checks also require that the live origin is still idle
  when running and that its transcript head has stayed stable, because a native provider can
  take its snapshot asynchronously. A busy origin can use the same-selection fresh route
  with the frozen excerpts. A changed identity yields a visible stale-context failure. The
  runtime returns the frozen provenance with the outcome and keeps native session IDs private.
- The Codex sidecar keeps native instruction files (`~/.codex/AGENTS.md`, instruction-file
  keys) that the overlay cannot blank; the quota check still refuses them. The parent sees the
  same files, and sidecar authority is enforced at the tool boundary rather than by instructions.
- The runtime routes (`internal/runtime/sidecar.go`) reuse the quota check's isolated
  process. Claude gets a non-persistent session with no built-in tools, settings layers or MCP.
  Codex has no tool allowlist; its `CODEX_CONFIG` overlay sets a read-only sandbox, `never`
  approval and disabled web search. It also disables every pinned default-on tool feature.
  Codex ACP sends its mode's sandbox and approval policy with every prompt, overriding that
  overlay. Its default mode would auto-approve `apply_patch` in writable temporary paths. The
  sidecar therefore starts the adapter with `INITIAL_AGENT_MODE=read-only`. No prompt is
  sent unless `session/new` confirms that mode; any edit then needs approval, which the sink
  refuses before it takes effect.
  On both, any tool call or permission request outside the attempt's retrieval tools fails the
  attempt as `isolation_violated`. Initial bounds are 128 KiB input, 16 KiB output and three
  minutes.
- R8 cleanup ownership: each provider session an attempt creates is recorded in
  `sidecar_cleanups`, with the creating backend ID, model key and provider type, before the
  consumer learns of it. The record is independent of the consumer's state, so edits, resolves,
  retries and restarts never drop it. It clears when the attempt confirms disposal; otherwise
  the server worker retries it every five minutes. The retry uses that backend's configuration
  and the sidecar's isolation, never the origin's current selection. A removed or retyped backend
  keeps the disposal owed. Claude rows clear without config, because those sessions are never
  persisted. Disposal rebuilds the environment from current config, so it relies on the backend's
  Codex home staying the one that created the session. Follow-up lists report owed disposals as
  `cleanup_owed`.
- R8 scratch ownership: each attempt's temporary working directory is created in the system
  temporary directory as `chuck-sidecar-<home tag>-<random>`, where the tag is a hash of the
  owning Chuck home. It exists before any provider session, so no cleanup record can name it.
  Before the follow-up worker starts, while no sidecar of that home can run, startup removes
  every real directory carrying the home's tag. Other homes' directories, untagged
  directories and symlinks are left alone. Two servers sharing one home are already outside
  the startup fence's assumptions.
- Fresh contextual fallback is required when native isolation cannot satisfy R3–R4. It may
  lose prefix reuse; cache efficiency cannot weaken isolation or latest-context correctness.

## 6. Traceability

- Feature authority: FS-24.R1–R3/A1–A2. Consumer: FS-23. Persistent fork remains FS-01.
- R1/R5–R6 implement current-context/evidence selection; R2–R3 provider routing; R4/R7–R9
  read-only isolation, private results and disposal; R10 covers both acceptance journeys.
- R7/R8 stalled-input coverage: `TestSidecarDeadlineInterruptsStalledStdin` requires the
  fake ACP peer to see a partial prompt frame, then verifies the deadline, retained
  provider-session cleanup obligation, adapter reaping, scratch removal and a healthy next attempt.
- Verified existing seams: `internal/runtime/{fork,subagent,quota_check,revision}.go`,
  `internal/runtime/{runtime,registry,chat}.go`, `internal/contextref/{limits,peer,service}.go`,
  `internal/transcript/{reader,project}.go`, `internal/server/{launch,transcript_window}.go`.
  These are integration precedents, not shipped contextual-sidecar implementation.
