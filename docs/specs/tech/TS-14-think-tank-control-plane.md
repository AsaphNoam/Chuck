# TS-14 — Think Tank control plane

**Status:** Partial
**Code:** `internal/state/`, `internal/server/`, `internal/runtime/`, `internal/messaging/`, `ui/src/features/`
**Absorbed:** —

## 1. Scope

FS-21's approved independent-session deliberation over a SQLite-owned append-only room artifact.
The selected boundary is explicit agent publication through the existing MCP gateway, ordinary
host activations, and REST/SSE for the UI. Shipped 2026-10-06; §5 lists the deviations.

## 2. Design & constraints

- **R1** — One server-owned Think Tank service progresses rooms over existing lifecycle
  and runtime services. `internal/state` is the sole SQLite writer of rooms, membership, attempts,
  published entries, queued input and retained activity. No synthetic provider agent, separate
  process, repository artifact, agent-written canonical file or expiring-mail conversation is added.
- **R2** — Each room selects one opportunity and owns at most one active attempt,
  including closing/judge work. Participants keep ordinary identities and provider histories.
  Use `server.launchAgent` with its existing `launchOptions.AgentID/Generation` reservations and
  full composition/registration/rollback for new participants and the fresh judge; use ordinary
  resume for stopped agents. A stopped speaker whose resume fails before its attempt commits holds
  the room with a reason rather than being retried by each sweep; a lost resume race stays
  transient, and a room that changed during the resume leaves the resumed agent running idle for
  the next selection. Verify the selected opportunity and pipeline origin in the transaction that
  records a pre-admission hold. Independent openings retain the eligibility rules in R23.
  Persist setup intent/reserved identities before launch effects.
  Partial setup retains created normal agents and exposes the failed slot; explicit retry does not
  silently duplicate them. Discussion starts only after setup is complete.
  Each pending setup slot claims durable `launching` state before ordinary launch; Pause/End
  prevent later claims, End abandons unstarted slots, and deletion refuses an in-flight claim.
- **R3** — Add `think_tank` to the closed activation registry and bounded executor.
  Its fixed instruction names the room tools; goal, peer messages, role instructions and allowance
  are pulled as data, not persisted in role/session prompts. Use `Registry.StartActivation` under
  the shared server lifecycle claim. Its `before(turnID)` callback atomically verifies room revision,
  project/agent eligibility and absence of conflicting task execution, then commits the attempt,
  concrete generation/turn id, context head and ordinary messaging-budget reset before the provider
  frame. Pending activation is keyed by its room attempt, not unread status. Busy/private/assigned
  work holds the same speaker; room dispatch never uses human `SendPromptOrHold`.
  Running-agent admission holds the existing agent/project archive start lease through the
  provider frame and rechecks live project and agent eligibility in `before`. Room attempts and
  task reservations mutually exclude each other in SQLite; missing/unreadable projects hold.
- **R4** — Extend common runtime emission with the actual executing turn id, separate
  from the reserved-successor counter. Pass the original id through terminal emission before
  starting held/Steer successors. Source generation/turn ownership travels internally with normalized
  events and live notices and is saved in room snapshots. Child activity inherits its original
  ownership when announced. Never infer source from current counters, registry generation or time.
  Unowned legacy/terminal activity is not guessed into a room. No ACP wire extension is required.
- **R5** — Each immutable attempt owns a random turn token, participant/role, generation,
  runtime turn id, phase and frozen context head. `submit_think_tank_turn` stages one terminal intent:
  `reply`, discussion-turn `pass`, authorized `leave` with optional message, or `decline_closing`.
  Judge reply kind is server-derived. Reply requires nonblank text; leave accepts omitted text; pass
  and decline accept none. A completed pass charges one turn, advances the read checkpoint and
  publishes a bodiless `pass` entry; settlement ends discussion with `nothing_further` once every
  eligible member has a `pass` entry after the last non-pass entry (FS-21.R52–R53).
  Exact replay returns the same staged receipt; conflicting, foreign, ended or stale
  submissions do not mutate state. A staged receipt does not promise publication or charge allowance.
  A completed authorized departure charges one turn even without a message; declining the sole
  closing opportunity charges none and does not advance the member's read checkpoint.
- **R6** — Matching successful provider completion finalizes that intent through the
  common event/completion seam. Match attempt, token/activation ownership, source generation and
  captured executing runtime turn id, never the mutable current registry state. One state
  transaction seals ownership, publishes the contribution
  or departure, updates completed allowance and actual read checkpoint, applies queued input and
  pause/end/rotation state, and retires its activation. Seal before a private successor can write as
  the room actor. Missing submission, cancellation, error, truncation, lost completion or capture
  failure holds for explicit intervention, without charging or automatically retrying. Assistant
  output is never silently substituted for an absent staged reply.
  Ordinary and quota-continuation startup share exact-attempt compensation when admission
  commits but prompt preparation or status/start fails before provider delivery: remove its
  capture and fail its captured generation/turn through the existing retryable failure sweep.
  Compensate every committed start refusal, including a refusal without an error. On resume,
  record the failure or retain its retry obligation before the resume callback returns.
  Such failure publishes no contribution and charges no completed allowance.
- **R7** — Read checkpoints are per-member rows. Turn admission freezes the published
  conversation head. Bounded ordered reads record contiguous delivered progress for that attempt,
  not the committed checkpoint; submission requires delivery of its full new conversation view.
  Successful finalization alone advances to that watermark, never latest seq or its own reply seq.
  Default delta reads suppress already authored own content while scanning continuation, avoiding
  duplicate input without skipping interleaved annotations. Older/detail reads remain explicit.
  A delivery checkpoint does not prove model memory; identify known native context rebuilds and
  permit paged reconstruction without rewriting private history.
  Continuation binds caller and attempt identity as well as room/view/head; invalid entry
  positions, out-of-range offsets and offsets inside a UTF-8 rune return the typed cursor refusal.
- **R8** — Independent openings use the same single-floor seam but withhold completed
  answer/activity in durable staging. Successful opening completion charges one turn without
  offering other opening bodies. One transaction publishes all completed openings in configured
  order at the barrier, followed by queued user input. Manual End publishes completed openings as
  a partial set, records missing ones and undiscussed input, then ends participation. Failed openings
  do not replay completed peers. Ordinary same-user/provider context isolation is not enlarged.
- **R9** — Room messages and Room annotations are durable ordered boundary inputs.
  Publish source annotation before selected-agent/new-agent delivery. Reuse transactional ordinary
  mail insertion and the existing normal launch/delivery seam for New task. Room/entry/file anchors
  are distinct from provider transcript seq. Stable command/receipt identities distinguish a retry
  from a new send; cancellation/failure preserves drafts and cannot silently duplicate delivery.
  Selected-agent annotation history, ordinary mail and its pending activation commit in one
  SQLite transaction; exact command replay creates no second delivery.
- **R10** — Copy matching normalized room-turn activity into room-owned storage as it
  arrives, including source seq, generation/turn/child scope and frozen actor/project/cwd provenance.
  Private user/Steer prompts and unrelated turns are excluded. Tool/diff/result/permission payloads
  survive source deletion; failed attempts retain identified activity without a false contribution.
  Existing reasoning notices stay live-only. Registered internal Chuck coordination/context tools
  use one shared public activity projector with compact action/outcome receipts; raw arguments and
  results containing tokens, read receipts, repeated peer bodies, private mail/context/task payloads,
  registry credentials or private launch configuration are not copied into room rows, REST or SSE.
  This preserves ordinary private provider transcripts and exposes each room action's occurrence
  and outcome without importing incidental private data. Storage failure prevents final publication. Late
  child activity keeps origin ownership and cannot create a turn or charge allowance.
- **R11** — Agent room actions use token-bound MCP identity, the authoritative tool
  registry, shared result/error classification and registry-derived approval exemptions. Caller,
  speaker and role are server-derived; a room id/turn token cannot grant nonmember access. No agent
  room action creates, edits membership, manually ends or deletes rooms. Registration and revocation
  stay on generation-scoped teardown. REST stays under `localOnly` and TS-05.R3; room routes do not
  enter the phone allowlist. Shared content is data, not provider/system instruction authority.
- **R12** — Room history has no cascading agent/project foreign keys. Explicit room
  deletion removes only room-owned data. Capture readable identity and source cwd/path context before
  dispatch; deleted sources become intelligible tombstones, never same-name replacements. A room
  file route reuses the local bounded regular UTF-8 reader and absolute/relative semantics against
  retained source context, including typed failures and file annotation capture. Viewing does not
  archive unselected file contents.
  Source references retain their attempt-to-workspace association; direct contribution and diff
  links resolve those references independently of opening Files, including after agent deletion.
- **R13** — Pause/End are durable requests, settled after active room work; End suppresses
  future participant/closing work and does not cancel private activity. Discussion-ended and judge
  state are independent. Launch the configured fresh judge only after final discussion/input
  publication, for one completed synthesis. Failure supports explicit configuration repair/retry
  without reopening discussion. Room completion/deletion stops neither participants nor judge.
- **R14** — Startup holds unfinished rooms and fences uncertain attempts. Read, idle,
  sweep, startup and duplicate callbacks never replay an attempted provider effect. Explicit retry
  creates a new attempt/token; restored eligibility plus explicit resume can admit unattempted
  work. Old generations/turn ids/tokens cannot finish a later attempt. Delete only paused/ended
  rooms with no active attempt; atomically revoke pending room activations/work, including an
  unstarted judge. Stale reads fail and delayed producers cannot launch or recreate deleted rooms.
  Generation-scoped agent exit fails and releases its running room attempts and capture, including
  requested Stop paths without a terminal event; no contribution allowance is charged.
  A committed quota interruption releases the exact attempt's capture before reading room detail
  for notification. A failed quota write leaves capture with the running attempt.
- **R15** — UI uses a full room route, project creation/list entry and distinct Archive
  room entries without changing legacy agent Archive payloads. Reuse scoped `foldTranscript`/
  `appendRenderedEvent`, `groupTranscriptRows`/`ToolRun`, content renderers and annotation helpers;
  equal tool ids from different actors/attempts never merge. Render contributions as attributed
  room items; activity renders in attempt-scoped disclosures only for a live or unfinished
  attempt with no published entry, never between published entries. Retained activity records carry
  the server-derived publication state for their attempt so independently clipped entry and activity
  windows compose correctly. Bind permission/child actions to their original source under an atomic
  generation/turn guard; stale activity is read-only. Participant
  links reach ordinary cards/conversations; normal agent views identify room work. Use existing
  presentation contracts and all three appearances, without a new renderer or design framework.
  Read-only settled activity keeps disclosure, copy, file viewing and annotation controls usable;
  only stale source mutations are refused.
- **R16** — After durable commit, emit versioned `think_tank_update` summaries.
  `think_tank_activity` carries bounded owned live activity/notices. Hydration/reconnect uses atomic
  snapshot/subscription plus bounded REST refill; revision/entry gaps refetch rather than guess.
  Browser windows/drafts are bounded and reset on room change/deletion. SSE is notification, not
  authoritative history, and blind openings are not offered through either room stream before publication.
  Entry and activity windows retain the newest 5,000 records with explicit clipping notices.
  Files/Commands inspect the newest 10,000 visible activity records and report clipping; retained
  earlier records remain accessible through sequence-based REST windows.
- **R17** — Initial bounds: requests 256 KiB; submitted reply/input UTF-8 text 64 KiB;
  nonblank goal 8,000 runes; participants 2–32 and individual limits 1–1,000; agent conversation
  pages 32 KiB entry/activity text with continuation and separately bounded goal/metadata;
  REST activity windows 500 records/1 MiB; executor batches 32.
  Capture caps are 8 MiB per normalized record (the existing transcript-record ceiling) and 64 MiB
  per attempt. Per-turn Chuck tool correlation admits at most 256 distinct IDs of at most 4 KiB
  each. On overflow, release the IDs and use truncation markers for tool calls, updates and
  results through the end of that turn so an unrecognized follow-up cannot expose private data.
  Preserve identity/anchors
  and explicit truncation markers for bounded display payloads. REST byte limits include encoded
  record metadata; an oversized first record becomes an explicit bounded display marker with the
  same sequence/attempt anchor so pagination progresses. Never silently truncate a submitted
  contribution. Enforce before allocation/expansion, return typed refusals and preserve drafts.
  These bound work/memory and completed contributions, not spend across manual retries.
- **R18** — §3 is the closed initial interface inventory. Update shared result/approval
  contracts, producer-derived action lists, independent Go↔UI fixtures and progressive embedded
  `operating-chuck` knowledge together. Turn-specific room data stays outside frozen launch config.
  Implementation closure follows TS-06.R5 and §4's focused matrix; fake peers cannot satisfy
  credentialed provider acceptance.

- **R19 (shipped 2026-10-08)** — Pipeline room creation reuses R2's normalized setup/reservation and ordinary
  launch composition with every member/judge new and project fixed to the run. A shared transactional
  create helper accepts trusted pipeline origin plus bounded immutable stage context; standalone
  create cannot set that origin. Persist goal/objective, declared inputs/output contract and run/stage
  attribution as room-owned context before launch, so run deletion does not erase what participants
  received. The ordinary bounded room goal names the stage; the full run goal/objective appear in
  this stage context and the room's visible goal area, rather than being clipped into R17's goal
  field. Extend the existing paged room-context read with an attributed `stage_context` section
  using R7/R17's byte limits, UTF-8 continuation and read receipts; every participant and judge reads
  it before submitting. Keep stage data outside frozen provider/system prompts. Origin provides
  provenance and recovery linkage, not private-transcript or cross-project authority.
- **R20 (shipped 2026-10-08)** — A pipeline origin adds the run/stage-open check to setup claims, room
  activation admission, resume/retry and judge reservation, atomically with the relevant state claim.
  Shared state methods behind every existing room mutation (including End, messages and annotations)
  enforce the relevant origin/closure guard; stale actions return the existing typed conflict without
  changing the run. After stage completion, room messages remain closed, while ordinary retained
  inspection and selected-agent/New-task annotation follow-up remain available outside run ownership.
  No room HTTP End/Resume/Retry can reopen a stopped pipeline. Pipeline Stop is a distinct durable
  closure request from normal End: suppress future work, retain committed history and queued input,
  abandon unstarted slots/judge, cancel only the captured room-owned turn, then release its ownership.
  Unpublished cancelled contributions are not invented or charged; retain failed activity honestly.
  TS-09.R54 owns convergence before run stop. R13's standalone End/completion behavior is preserved.
- **R21 (shipped 2026-10-08)** — A successful finalized judge contribution remains canonical room data;
  TS-09.R53 consumes its immutable entry through the task result authority after commit. Stage output
  acceptance is independently idempotent and recoverable if a post-commit kick fails; it does not
  rerun the judge. Required synthesis output limits are returned in pipeline judge context and
  enforced before staging. Failure/retry preserves discussion and previous judge attempts, and
  pipeline pin checks join guarded room deletion in its transaction. Read/hydration exposes pipeline
  origin and current recovery state; all room projections retain existing privacy/activity scope.
  No new MCP action, provider feature, direct-action transport or remote room route is needed.

- **R22** — Persist a normalized room `title` (1–120 Unicode runes) separately from
  goal and include it in normalized create intent/replay matching. UI creation requires it;
  absent/blank legacy API input and existing rows use the first 120 runes of the whitespace-folded
  goal, with no goal/history rewrite. A forward migration adds title and backfills only that field.
  There is no rename endpoint. New participant and fresh-judge launch intent sets ordinary
  `launchRequest.Group` to the title before reservation/launch, using existing `launchAgent`
  composition. Ready/existing slots are never regrouped; judge repair/retry applies the same group
  only when creating a fresh identity. Existing project/group/order/lifecycle mechanisms remain.
- **R23** — FS-21.R48 narrowly supersedes R2/R8's one-attempt constraint during
  independent openings. Replace the running-room uniqueness with one running non-opening attempt
  per room plus one running room attempt per agent across rooms. Admit each opening independently
  in the existing `before(turnID)` transaction using phase/control, fixed-member eligibility,
  absent running/withheld/completed opening, task-exclusion and R20's pipeline closure guards.
  Opening starts, resume and retry share those guards and cross-room agent exclusion. Sibling completion,
  queued-input or ceiling revisions must not falsely veto another eligible opening; strict
  selected-opportunity/revision admission remains for non-opening work. No opening epoch or
  second execution service is needed: fixed membership and irreversible phase progression make
  the member/attempt identities sufficient. Freeze each attempt's own head/token/source tuple;
  shared inputs remain held until opening publication. State guards also prevent opening/non-opening
  coexistence, even though distinct partial indexes alone do not prove that exclusion.
  The existing bounded per-room dispatcher starts eligible opening activations/resumes concurrently
  through the ordinary lifecycle/start leases, with at most 32 in-flight opening starts per room
  and 128 process-wide across the existing four room workers. Keep the per-room dispatch claim
  across those bounded starts, not across provider completion. A busy member stays unattempted
  without blocking eligible peers. Holds/Pause/End suppress later admission; running siblings settle
  independently and are not cancelled by another opening's failure. Barrier/partial-End settlement
  waits until no opening attempt is running, publishes withheld entries/activity in member order
  once, and retains failed/completed peers for explicit recovery. Startup/exit/delete/capture guards
  enumerate all active openings; generation/turn matching and per-attempt byte budgets stay intact.
  An admission committed before Pause/End may settle; an admission losing that transaction race
  starts no provider frame and stays unattempted on Pause or is abandoned by End. Retry never
  bypasses a later pipeline Stop. Failed members are not readmitted by a sweep or ordinary Resume:
  user-controlled explicit turn retry authorizes their next attempt. Extend `{target: "turn"}`
  retry with `attempt_id` and a stable `command_id` for opening retries, validating that failed
  attempt's room/member/opening identity. Exact replay returns its acknowledgement; conflicting
  command reuse or ambiguous multi-failure legacy retry refuses. A paused retry authorizes recovery
  without starting until Resume; preserve other unresolved failure holds. Partial-End/closing/ended
  retry refuses, preserving history. Unattempted eligible slots may proceed after explicit recovery,
  never completed/withheld peers. Existing unambiguous legacy retry shapes remain accepted.
- **R24** — Add an atomic state mutation for an absolute higher participant cap,
  exposed as `POST /api/think-tanks/{id}/participants/{agent_id}/turn-limit` with
  `{command_id, expected_limit, limit}`. Require 1–1,000, `limit > expected_limit`, a participant,
  phase openings/discussion, no End/closing/judge/run-closure authority and the applicable R20 guard.
  Compare `expected_limit` to the current cap inside the same transaction; concurrent changes return
  typed conflict without overwriting. Store command intent/result keyed by room/command so exact
  replay returns its acknowledgement and conflicting reuse refuses. Keep this receipt separate
  from shared message inputs: a budget change is not a conversation contribution. Receipts are
  room-owned and removed on room deletion; successful increases are bounded by the finite caps.
  Update cap and
  exhausted→active eligibility atomically, preserving departed state, completed/checkpoint counters,
  control/holds and active attempts; increment room revision, commit, then emit the normal update.
  A saved change is acknowledged before dispatch; it never uses Send/Steer. Context reads and later
  activation read authoritative cap, while already-delivered instructions remain historical facts.
- **R25** — Extend shared-message input with optional bounded structured mention ranges
  `{agent_id, start, end}` over UTF-8 bytes of the submitted body. UI picker selection retains the
  id/range, updates unaffected ranges and invalidates edited mentions; labels are presentation,
  never identity. The server validates at most 32 nonoverlapping, rune-boundary ranges and recorded
  live participant targets (not judge/departed/deleted) within the existing request/text limits,
  then snapshots addressee id/name/project in the input/entry context. Exact command replay includes
  mention intent; invalid/stale targets refuse without discarding drafts. Existing messages without
  mentions retain their meaning. Plain body text/file tokens are never parsed into target authority.
  Published room/agent-read entry projections expose the attributed addressees, and context guidance
  explicitly says when the caller is addressed. Reading requires the same full-view receipt; no
  private prompt, extra activation, membership grant, speaker reorder or new MCP action is added.
  All participants can read the same shared body/targets, subject to existing opening isolation.
- **R26** — In the successful judge-finalization transaction, insert an immutable
  agent-owned synthesis read projection with exact body, room/title/entry/attempt attribution,
  judge id, completion time and source generation/runtime turn id/completion-event seq. Key it
  uniquely by room/entry; pass the actual completion event seq from `finishThinkTankTurn`. Its
  foreign key follows ordinary agent-history deletion, never room deletion. Canonical room entry
  and this result snapshot commit atomically; failed/uncertain/staged attempts create neither result
  nor successful receipt. Duplicate finalization cannot duplicate the snapshot. This bounded
  read projection satisfies independent agent-history retention without a second provider writer,
  invented assistant event, cross-store outbox or new runtime event kind.
  Add local-only `GET /api/sessions/{id}/think-tank-results`, ordered/cursor-paged with at most
  500 records/1 MiB encoded per response and the existing 64 KiB per-result body bound. The ordinary
  desktop transcript/archive renderer merges a source-attributed synthesis row at its captured
  completion anchor; provider NDJSON/context remains unchanged. Result identity is distinct from
  provider seq and room anchors; copy/Markdown and room-source inspection retain their existing
  source availability rather than inventing a provider transcript anchor.
  An anchor outside the loaded window waits for that window; an unavailable source anchor still
  offers the retained result with truthful source-unavailable framing. After commit, room updates
  invalidate/refetch the judge result query, including live clients arriving after completion.
  Room-link metadata marks a deleted room unavailable without deleting the result. Do not blend
  the result into an incidental provider assistant delta or change provider history/search records.
- **R27** — Extend existing version-1 room create/list/detail/entry/read shapes with
  optional-compatible title, stable member summaries/allowances, shared addressee snapshots and an
  explicit `active_attempts` array. Preserve old fields; singular `active`/`active_agent_id`/
  `current_actor` describe a sole active attempt only and are absent/empty for multiple openings.
  All REST/SSE/pipeline projections clear stale singular actors on that transition; new consumers
  prefer the explicit array when present rather than carrying forward an earlier singular speaker.
  Lists/summaries carry the full bounded roster and judge presence/status needed for cards
  without per-card detail fetches or launch-setting disclosure. Remaining allowance derives from
  cap/completed and departure state; totals exclude departed/judge members and never subtract
  an unfinished attempt as a completed contribution. Add an indexed `agent_id` list filter for
  participant/judge membership, independent of current busy state, retaining the existing 200-room
  bound and explicit clipping feedback. Existing records/callers remain readable; new arrays marshal
  as `[]`. SSE stays invalidation plus bounded owned activity: no hidden opening data in summaries.
  Register the new REST surfaces under `localOnly`, outside the phone allowlist, reuse structured
  errors and keep membership-scoped MCP access unchanged. Update producer-derived Go↔UI fixtures,
  Zod consumers, shared room projectors and embedded operating knowledge together.
- **R28 (planned)** — Closure extends R18's focused matrix with FS-21.A33–A37 and FS-02.A53/
  FS-03.A52–A53: independent overlapping provider frames, per-agent admission races, opening
  isolation/barrier/failure/Pause/End/restart, increase/replay/end races, mention range/identity and
  full-context delivery, synthesis/result atomicity/reload/archive/deletion and group launch/retry.
  Use state/server/runtime race tests in both Go variants, serialized wire fixtures and affected
  UI tests/style/build checks, then TS-06's applicable closure once. Render the real built UI at
  1024px and wider in all three appearances, including a side-by-side normal/room composer check.
  Existing credentialed Claude/Codex room-tool/approval/resume gates remain distinct from fake
  evidence; extend the finite probe to addressed input and the readable exact judge result.
- **R29 (shipped 2026-10-15)** — FS-21.R54–R55 add two immutable room columns: `judge_instructions`
  (≤ 8,000 runes, refused without a judge) and `attachments` (JSON descriptor array). Create accepts
  either the JSON body or `multipart/form-data` whose first part `room` is that body plus
  `files:[{part,name}]`, followed by the declared parts in order. Bytes stream into the shared
  `attachment.Store` under the room-owned conversation key `tt-<command_id>` before the create
  transaction, with the ordinary per-file/total/count limits; the intent records descriptors without
  opaque ids so exact replay matches, and a replay or failed create removes the request's new blobs.
  Committed blobs are retained; room deletion deletes the key. `read_think_tank`'s first page adds
  `attachments:[{name,mime_type,size,path}]` for every member and `judge_instructions` for the judge
  only, and the detail wire lists attachment names plus the retained `judge.instructions` field for
  operator display. Pipeline rooms carry neither.

- **R30 — Persist project-independent template snapshots (FS-21.R60–R61).** Add a
  versioned template record to the existing owner-only SQLite state, independent of room, agent
  and project lifecycles. Store its opaque id, name (1–120 runes), save command identity and
  normalized intent, and a typed setup payload. The payload contains ordered participant rows
  (portable launch choices, cap, leave flag, instructions), openings, and optional judge launch
  choices and instructions. Portable choices are allowlisted to persona id, backend, model,
  effort, fast and optional launch name. Never copy full launch requests, session snapshots,
  project/workspace paths, resolved prompts, environment, credentials or conversation identifiers.
  Resolve persona and provider configuration using ordinary fresh-launch rules in the destination
  project. An explicitly saved choice that is unavailable requires repair instead of substitution.
  Store the payload's schema version on the row and decode each payload by its stored version;
  an unknown version is a read error, never a reinterpretation as the current shape. The stored
  intent is a SHA-256 fingerprint of the normalized save request, so no source room or agent
  identity persists; migration 73 fingerprints rows saved before it.
- **R31 — Share template normalization across both save entry points.** A draft save
  accepts setup metadata only. For an existing-chat row, the server reads the authoritative
  `state.Agent` launch choices; the identity is lookup input only. A room save reads the committed
  setup and current configured caps from one SQLite snapshot, projecting fresh rows and the judge
  from their retained launch intents and existing rows from authoritative agent metadata, whatever
  the member's current interface; only a draft lookup requires a chat. The room read is limited to
  setup and roster, without attempts or queued input. Each save surface retains its command id for
  an identical retry and rotates it on a changed request or acknowledged save. If an
  existing row has no recoverable launch choices, fail the save with an actionable row error.
  Normalize and persist the whole snapshot in one transaction with no launches or room mutation.
  Exact replay of a save command returns the committed template even if the source room or agent
  has since changed or disappeared. Reusing the command for a different request is a conflict.
  Apply R17's byte and roster bounds and R32's instruction bounds to the setup payload. Bound the
  summary list with stable pagination and read one bounded payload at a time. Return typed errors
  and preserve draft state on save or load failure. Routes inherit R11 and TS-05.R2–R3.
- **R32 — Keep participant instructions in room context (FS-21.R63).** Add an immutable
  optional `instructions` field to each participant in the room-create request (JSON and multipart
  metadata), durable member row and local room-detail participant projection. Limit each to 8,000
  Unicode runes under R17's overall admission budget. Include nonempty instructions in normalized
  create/replay identity; omit empty values so prior commands still replay, and give legacy rows
  and existing pipeline creation paths empty defaults. In `read_think_tank`, include
  `participant_instructions` only on the first context page for the caller's current authorized
  participant attempt. The value comes from that member row and survives retries; the result's
  guidance identifies its room-turn scope. Reuse R10's compact public activity projection so raw
  tool results never carry these instructions into shared room activity; ACP mapping also removes
  the key from an adapter's echoed tool result before transcript, history or SSE. Keep the field out of
  history, peer and judge reads, SSE, launch configuration and ordinary private activations.
  Retain existing tool identity, read-receipt rules and provider protocol. Update embedded room
  guidance and result contract coverage with the additive field.
- **R33 — Use the ordinary room draft and launch path (FS-21.R61–R62).** The dashboard
  applies the loaded payload to its editable setup draft, projecting every slot into a fresh chat
  launch with the dialog's origin project as its initial project. Loading and editing use existing
  catalog choices and validators, preserve room-specific draft fields, and fence late loads from
  closed, replaced or changed-project dialogs. Reuse the normal launch editor for prefilling and
  editing an individual row. Only normal room create starts setup via R2. The template id is never
  runtime or room authority and is unnecessary to start. Cover persisted projection and idempotency,
  authority and redaction across REST/MCP/SSE, legacy replay, independent openings and retry in the
  affected state/server/messaging suites. Exercise FS-21.A43–A45 in the built desktop UI and fake
  provider journey as applicable, with narrow/wide rendering in all shipped appearances.

### Agent supervision

- **R34 (planned) — One room service, two callers.** For FS-21.R67–R73 extend
  the registered MCP gateway (TS-04.R84) with the operations in §3. Apply TS-05.R32
  in place of R11's exclusive operator controls. Derive a tagged human or agent actor
  at the transport, with the latter from the current MCP session only. Inject a narrow
  room service into messaging alongside the existing peer controls. Extract the application
  operations behind the HTTP room, template, activity and annotation handlers. Share
  validation, projections, state transactions, quota interlocks, update publication
  and engine wakeups. Do not proxy loopback requests or introduce a second scheduler.
  Keep TS-01.R79/R87 ownership across package moves. No new runtime or provider protocol.
  Authenticate each page. Serialize mutation admission against token revocation and
  replacement using the live caller generation through the durable claim. Release the
  guard before callbacks, dispatch or provider work. A lost claim has no effect.

- **R35 (planned) — Discovery and setup.** Project the ordinary launch catalog as
  stable IDs, display names, eligibility, available effort and fast choices. Include
  eligible busy chats. Omit environment, prompt and credential data. Resolve a template
  by immutable ID via R30–R33 into a fresh roster in the selected origin. Support the
  template alone or a complete edited draft produced from that projection, using
  ordinary create validation. Keep presence distinct from explicit false, empty and
  removed values. Recheck active projects, sessions and explicit launch choices at
  admission and normal launch. Apply R2/R17/R29/R32, including existing attachment
  counts and byte limits. Accept ordered named goal files as caller-supplied base64
  bytes, separate from the 256 KiB setup budget. Bound encoded input before decoding
  and enforce FS-21.R54 limits on decoded bytes. Use the existing attachment store
  and fingerprint ordered names and server-computed content digests. Refuse paths.
  Remove only this attempt's unclaimed copies on failure or replay. Reuse startup
  recovery for provisional copies. Retain committed copies through normal cleanup.
  Use the same portable setup normalization and transaction for template saves from
  drafts and rooms. Keep actor metadata separate from portable launch fields.

- **R36 (planned) — Command ownership.** Scope agent request IDs to durable caller ID
  and operation, disjoint from human and pipeline keys. Use a collision-safe internal
  command key. A key belongs to one retained room across receipts and launch claims.
  Fingerprint normalized caller intent, including explicit selection,
  instructions, ordered files and digests, before resolving mutable sources or generating
  IDs. Check replay before consulting current source availability and again atomically
  with the effect. Reuse existing room input, template, limit and retry receipts where
  sufficient. Add missing receipts in the same SQLite transaction as the mutation.
  A matching replay returns the committed identity and acknowledgement with separately
  labelled current state. Changed input conflicts. Refusals consume no key. A lost
  response never authorizes fresh work. On room deletion retain only an opaque digest
  of the agent creation key in a unique spent-key set for the database lifetime, in
  the deletion transaction across all paths. Refuse reuse as gone without preserving
  room content or restoring any row. Other room commands require the exact non-reused
  room ID. Deleted targets stay gone. Template saves retain R31 replay after source loss.
  Do not unlink retained attachments before deletion commits. Persist exact blob cleanup
  work in that transaction, then remove only those IDs. Drain unfinished cleanup on
  restart, retry idempotently and surface unresolved errors. A failed SQL commit leaves
  the room readable. Never prune another request's copies under a reused store key.

- **R37 (planned) — Authorship.** Add a backward-compatible SQLite migration for
  receipts and attribution. Store actor kind, stable ID and display snapshot with new
  rooms, templates, controls and pending input through publication. Record instruction
  provenance separately from the actor performing a save or launch. Preserve source
  provenance for unchanged briefs on template use, room capture and desktop edits.
  Carry optional source template ID and original row index or judge reference through
  draft save and launch on both surfaces. Move that reference with its row on reorder,
  drop it on removal and compare retained text at admission. Resolve authors only from
  the stored source. Attribute new or changed text to the submitter. Keep pipeline sources distinct.
  Legacy human input and existing pipeline records retain their meanings. Actor metadata
  never grants authority or resolves to a replacement. Project it through room detail,
  controls, template detail, history, mentions, annotations, private delivery, turn
  guidance and desktop reload. In turn reads, the shared-input entry kind stays
  stable and the `actor` field identifies the sender, even when a display name
  equals a human label. Mention guidance applies to human and agent senders.
  Never label an agent as the user, including a reused
  judge brief. Keep control attribution room-owned and outside discussion sequencing.
  Redact internal tool payloads and echoed instructions in capture, transcript events,
  SSE and logs under R10/R32, without removing explicit inspection from its caller.

- **R38 (planned) — Read without joining.** Separate supervision queries from
  `read_think_tank`. Use published entries for discussion and final synthesis, R23's
  opening barrier and the retained activity/source projectors. Return revision, current
  ceilings, actionable failed slot and public attempt IDs needed for retry. Exclude
  turn tokens, read receipts, staged bodies, hidden activity and raw runtime events. Use an allowlist for
  setup and instruction fields, never raw launch configuration. Use stable ordered
  pagination with opaque cursors bound to caller, operation, selectors and high-water
  mark. Cap pages at 200 items and 32 KiB of content, splitting long text on UTF-8
  boundaries with continuation. Bind multipart detail reads to revision and identify
  stale continuations. Preserve source limits, truncation notices, file type and identity
  checks. Resolve file references from room sources and recorded paths without reading
  host file contents. Fetching information has no scheduling, checkpoint or floor effect.

- **R39 (planned) — Apply controls at the room boundary.** Check membership in the
  target room in the write transaction, independent of the caller's current activation.
  Reject shared input from recorded participants (including leavers) and judges, and
  any increase directed at self. Guard all three annotation targets before any launch
  or mail and again at publication since even private delivery records an immediate entry.
  The launch claim and committed input receipt share the same request identity
  across destinations. Each writer checks both under its write transaction.
  Permit selected and new agent targets for members only after End has settled with no
  judge or a finalized synthesis. Only R6 permits their contributions.
  Preserve normal nonmember intervention ordering, held input and mention offsets.
  Resolve anchors and recipients server-side. Reuse atomic annotated history and mail
  delivery. Before a new-agent launch, persist a room-owned command claim with its
  reserved agent ID and generation. Serialize competing claims. Refuse deletion during
  active launch or delivery. Record the launched target before delivery and settle its
  receipt with mail. On interruption reconcile the exact reservation against durable
  launch evidence. Never automatically repeat an uncertain launch. Surface an unresolved
  or failed target with its ID for inspection. Exact retry may finish undelivered mail
  to the confirmed original target once. A missing target cannot silently be replaced.
  Release abandoned claims on recovery so eligible deletion can discard residual work.
  Retry a refused release from the room loop without ending a later delivery claim, and
  report delivery as pending meanwhile.
  Check expected revision for controls, plus existing target, attempt, limit, pipeline
  pin, setup, quota and judge guards. Deletion requires an explicit matching room ID
  acknowledgement at the inspected revision. Detail names pending work and synthesis
  that would be discarded. Apply R12 cleanup to the room alone. No agent control grants
  provider consent, changes a pipeline cursor or acts as another member.

- **R40 (planned) — Delivery and checks.** Use FS-17.R23, register all new tools in
  the derived catalog, update approval identity, capture and refusal inventories, and
  cover FS-18.R24 in the packaged skill and overlays. Keep R11 turn tools unchanged
  except for accurate attribution and guidance. Test stale generation at commit,
  concurrent replays, failed attachment staging, lost responses, source deletion,
  retained controls and restart against real SQLite and registered tools. Include lost
  annotation launch acknowledgement, blocked deletion, all member destinations, failed
  deletion commit, post-commit cleanup interruption, two failed openings retried by ID,
  template row removal/reordering and an edited judge brief. Verify parity
  with the desktop, operator API and pipeline paths under FS-21.A49–A52. Retain phone
  denial, opening isolation, legacy template decoding and current credentialed gates.

## 3. Interfaces & data shapes

R34–R40 add the following typed MCP operations. Each write takes a caller request ID.
Reject unknown combinations. A setup uses the existing create fields, with exactly
one existing ID or fresh launch per participant. Inspection returns bounded pages
with completion and continuation. Mutations identify the affected object and applied,
queued or held state, including the recovery target when one exists.

| Tool | Inputs and effect |
|---|---|
| `list_think_tank_options` | Projects, eligible chats, personas or model choices, optional project and cursor |
| `create_think_tank` | Origin, title, goal, optional files and template ID, explicit setup unless using template defaults |
| `list_think_tank_templates`, `get_think_tank_template` | Summaries or one portable setup by ID, cursor |
| `save_think_tank_template` | Name and exactly one draft or retained room ID |
| `list_think_tanks`, `inspect_think_tank` | Optional project filter for list. Detail by ID, entries, activity, source-qualified file references, commands or synthesis. Cursor as needed |
| `send_think_tank_message`, `annotate_think_tank` | Room, body and optional mentions, or anchored batch with overall instruction and delivery target |
| `control_think_tank` | Room, expected revision, pause/resume/end/retry/increase/delete. Retry target and applicable attempt or judge settings, participant and expected/new limit for increase, confirmed room ID for deletion |

The setup, save and inspection checkpoint uses `setup` for the complete roster and
judge settings. Template-only creation places fresh launches in `origin_project`.
Edited setups carry `brief_source` on a participant or `judge_brief_source` on the judge.
A source names `template_id` and either a zero-based `row` or `judge: true`.
Omitting effort uses ordinary launch defaults. An explicitly empty effort selects
no effort for that launch. Portable setups with an empty `effort` carry
`effort_explicit: true` only for that explicit choice. Legacy empty values use
ordinary defaults. Desktop room drafts use `room_explicit_effort` to carry an
explicitly empty choice through save or launch.
Creation returns `room_id`, `accepted` and the separate `current` setup state.
The portable library returns template list summaries and paged template details.
Discovery and inspection return `items`, `complete` and, when needed, `next_cursor`.
Each item has a `position` and `kind`. A large `value` uses ordered UTF-8
`json_fragment` pieces at that position, with byte `offset` and `continues`.
Concatenate those pieces before decoding the value. Room listings keep their initial
high-water position across deletion and new insertion. Detail continuations refuse
a changed revision or projection. Inspection projects `requested_launch` and
`confirmed_launch` separately, each with its project. A slot without a successful
launch has no confirmed settings. A failed settings read reports
`launch_read_error`. A synthesis view sets `available` only when
the published entry exists.

Agent controls send `action` and `expected_revision` from room inspection.
Retry uses `target` of `setup`, `turn` or `judge`, with `attempt_id` for a
failed opening and optional `judge` launch settings for judge repair. Increase
uses `agent_id`, `expected_limit` and `limit`. Delete uses `confirm_room_id`.
Control acknowledgements include `applied_revision` and separate `current`
state. Shared input returns its retained `input_id` and current publication state.
Annotations use an `annotations` array with an `anchor` of `entry`, `activity`
or `file`, a retained sequence or source reference, an excerpt and an
instruction. An optional `overall_instruction` applies to the batch. The
`target.kind` is `room`, `agent` with `agent_id`, or `new` with launch settings
in `target.new`. New-target recovery returns the reserved agent ID and delivery
state. Room detail includes the ten newest attributed controls in reverse
commit order. They do not consume discussion sequence numbers.

R22–R28 extend the initial interface inventory additively; the existing v1 fields and actions remain.

R18's initial REST family is `/api/think-tanks`: `POST` create/setup, bounded `GET` list, `GET /{id}`
detail, and `GET /{id}/{entries,activity,files,commands}`. `GET /{id}/sources/{source_id}/file` resolves a
retained room source. `POST /{id}/{messages,annotations,pause,resume,retry,end}` performs the named
human action; `DELETE /{id}` is guarded room deletion. Mutations carry stable command identity and
expected revision where state-dependent; exact replay returns the original acknowledgement.
Responses use versioned room types and standard structured errors; all collections are arrays.
Creation stores immutable normalized request intent separately from repairable judge settings;
replay reuses original reserved participant identities before any new identity is allocated.
Source ids are opaque immutable room-owned references, distinct from room/provider sequences.
Retry identifies the failed setup slot or participant/judge attempt; only judge launch-setting repair
is accepted after discussion starts. No retry edits goal/membership or replays a completed effect.

R30–R33 extend the first-party dashboard contract:

- `GET /api/think-tank-templates` lists bounded template summaries (`id`, `name`) with an opaque
  continuation. `GET /api/think-tank-templates/{id}` returns one versioned portable setup.
- `POST /api/think-tank-templates` takes `command_id`, `name` and exactly one of `room_id` or a
  typed `setup` draft with the existing-agent/fresh-choice distinction. It returns the committed
  summary. Collections encode as arrays. No remote, CLI, agent-side template or SSE route is added.
- `POST /api/think-tanks` accepts optional `participants[].instructions`. Local room detail exposes
  the saved value; `read_think_tank` adds the attempt-scoped field specified in R32.

```text
MCP read_think_tank(room_id?, cursor?, view?)
  omitted id resolves caller's current attempt; explicit id requires recorded membership
  view: context (default) | history | activity; opaque cursor bound to caller/room/view/head
  returns goal/phase/role/ceiling, attributed conversation/activity page, continuation,
  read receipt, and turn token only for caller's current attempt
MCP submit_think_tank_turn(turn_token, disposition, message?, read_receipt)
  disposition: reply | pass | leave | decline_closing
  returns staged receipt; room/actor/role derive from server state; publication follows R6
SSE think_tank_update: version, room_id, revision, phase/control, current_actor?, reason?
SSE think_tank_activity: room_id, attempt_id, actor/source tuple, bounded event/live notice
```

R1/R5–R9/R12 imply these state-owned records:

| Record | Durable fields |
|---|---|
| Room | id, goal, origin snapshot, phase/control/revision/rotation, pause/end reason, judge config/status |
| Member | room/id/order, actor/project snapshot, cap/completed, departure setting/state, committed read/context checkpoint |
| Attempt | id/token/role/actor, generation/runtime turn id, frozen read head/delivered progress, state, intent/receipt, final entry |
| Entry | room seq/id/kind, attributed source, immutable published content, attempt link, timestamp |
| Activity | room/attempt/source id and seq, generation/turn/child scope, normalized bounded payload, path/cwd, truncation markers |
| Input | command/id/order, user/annotation content and context, pending/publication identity, discussion coverage |

Published sequence belongs to the room; source sequence belongs to the provider session. Snapshot
identity is logical provenance. Attempt staging/capture is operational data until publication.
The generic activation points to its room attempt; it does not contain goal or contribution payload.
Context pages start at the committed checkpoint and end at the attempt's frozen head; history can
explicitly revisit older published entries. Oversized entries continue at UTF-8-safe offsets with
stable entry anchors. Activity-only/detail reads do not advance conversation delivery. Goal/full
metadata accompany the initial page; continuation avoids repeating already delivered bodies.

## 4. Invariants

Governing classes: INV §1–§11 and §13–§17. No new runtime/driver or external CLI invocation
is introduced. Any shared runtime guard/interface extension still joins every existing implementation.

R18's focused matrix independently observes provider frames, wire payloads and durable rows:
duplicate/stale publication, busy/private/task races, held/Steer-successor attribution, blind opening
barriers, UTF-8 pagination/read receipts, unseen input/checkpoints, store failure before publication,
failure after staging, late generation/child events, restart fencing, judge failure, source/room
deletion (including refusal during closing/judge attempts), public receipt redaction in rows/REST/SSE
and empty arrays. Add focused runtime/state/control-plane race tests to both Go variants
and affected UI tests/build/styles at final closure. Render creation → discussion → annotation/
private follow-up → End/judge → retained Archive at 1024px and a wider desktop in Core, Sky & Grove
and Studio. Credentialed Claude/Codex checks cover new room tools, approvals and native resume;
they remain explicit implementation gates, not design-time or fake-ACP claims.

## 5. Deviations & open decisions

- **Quota specialization (implemented 2026-10-11):** TS-10.R39–R44 extends R6/R23's
  explicit-retry-only failure recovery solely for FS-01.R40–R45's confirmed quota interruptions.
  The room owner preserves phase/member/opportunity and staged/published/withheld data, creates
  only a guarded continuation attempt with fresh execution authority and revalidates Pause/End and
  pipeline closure. Staged data from the failed attempt stays historical; a new authorized
  submission is required for publication, never a token transfer or inferred success. Successful
  publication and allowance accounting still require exact provider completion; no quota timer
  fabricates them. Implementation is in `internal/server/quota_dispatch.go`,
  `internal/state/quota.go`, `internal/state/quota_owners.go`, and
  `internal/state/think_tank_turns.go`, covered by
  `internal/state/quota_room_test.go`. Current provider reset timestamps remain unverified; the
  live-provider gate in FS-01.A28 is still owed.

- **Pipeline rooms (shipped 2026-10-08).** R19's attributed stage context is the room's first
  `stage_context` entry, so the existing paged read, delivery and read receipts carry it rather
  than a separate section. R20's Stop durably tracks setup already claimed and tears down its
  freshly launched idle runtime after that claim settles.
- The human selected SQLite authority and explicit room tools after reviewing canonical-file and
  automatic-assistant-publication alternatives. No material technical choice remains open here.
- Current normalized assistant output is a delta without publication intent. Explicit submission
  makes intended contribution/leave/closing decisions unambiguous, at the cost of a tool-call
  obligation; instructions and missing-submission recovery are specified rather than inferred.
- No provider bump, ACP multi-party identity, MCP resource/template adoption, direct-action
  migration, background judge, new sandbox or broad coordination framework is required. The
  paused FS-17.R20 direct-transport gate stays closed. Normal private provider context remains normal.
- Shipped shape (2026-10-06). The room's durable opportunity is its own state: the `think_tank`
  activation kind writes no `activations` row; the room attempt committed in `before(turnID)` is the
  attempt record. A dispatcher (`server/think_tanks.go`) progresses each room on its own goroutine
  on a 5s sweep plus kicks, at most four rooms at once, with a per-room claim keeping each room
  serial; launches and resumes in one room do not delay another. The per-attempt activity budget is
  a running UTF-8 byte total on the attempt row. The judge's read omits participant ceiling fields. Executing turn ownership is `runtime.Event.TurnID`, cleared after the terminal
  emission. Admission retains a hidden `session_meta` workspace-source marker so contribution
  file links work even without tool activity. Capture copies tool, diff, permission, error and child-activity records; assistant
  prose, prompts and reasoning are not copied. Child scopes freeze their original generation/turn;
  late child records keep that identity and are refused once its capture has settled, including
  while a later room turn is active. Room-source annotations publish an
  attributed text batch whose anchors are server-resolved (`/annotations` with target room or
  agent); selected-agent delivery commits annotation mail and the batch atomically. Pause/resume/end are
  idempotent and carry no expected revision; create, messages and annotations carry command ids.
  Retry targets are `setup`, `turn` and `judge`; a judge retry always launches a fresh judge.
  Unfinished attempt activity retains inspection and annotation controls; unresolved retained approvals
  render cancelled and cannot send a stale decision. Live permission actions use the ordinary
  per-agent decision endpoint, which already refuses a settled tool call.
- R18's credentialed Claude/Codex checks and the real-binary rendered journey remain owed.

## 6. Traceability

- Feature authority: FS-21.R1–R40/A1–A30; FS-02.R65/A47; FS-03.R69–R70/A50–A51;
  FS-05.R39/A22; FS-13.R26–R27/A17–A18; FS-17.R21/A12; FS-18.R19/A15.
  Shared extensions: TS-01.R37, TS-02.R42, TS-03.R55, TS-04.R84, TS-05.R25, TS-06.R33,
  TS-08.R87 and TS-11.R19. Existing task/pipeline semantics stay in TS-09/TS-10.
- Verified lifecycle/activation: `server/launch.go` (`launchAgent`, `launchOptions`),
  `runtime/{runtime,activation_kinds,chat}.go` (`StartActivation`, `settleTurnContext`,
  `finishTurn`, `emitIn`), `server/messaging_loops.go`, `server/task_dispatcher.go` (`dispatchTurnEnd`).
- Verified data/action: `state/activations.go`, `messaging/messaging.go` (`addTool`, `ToolNames`),
  registry-derived approvals in `server/launch.go`, `server/fileread.go`, `runtime/activity.go`,
  `contextref/limits.go`, `server/transcript_window.go`, `server/archive.go`.
- UI: `ui/src/store/transcriptStore.ts`, `components/chat/{TranscriptView,toolRun}.tsx`,
  `features/launch/NewAgentModal.tsx`, `features/dashboard/ProjectDashboard.tsx`, `routes.tsx`.
