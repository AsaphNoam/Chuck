# TS-17 — Linked chat agents

**Status:** Partial
**Code:** `internal/state`, `internal/server`, `internal/runtime`, `internal/transcript`, `ui/src`
**Product:** [FS-25](../features/FS-25-side-chat.md)

## 1. Scope

An ordinary persistent chat session has one optional link. The existing session owns
execution and history. The link controls grouping, navigation and automatic context.
FS-24/TS-15 disposable sidecars cannot supply the continuing, writable conversation.
No new backend, worker, background model, global event log or adapter extension is required.

## 2. Design and constraints

**R1 (planned) — Identity.** Add a SQLite relation keyed by child session identity with
an immutable origin, parent identity, project, creation command, start route and source
point. Use stored agent IDs at both ends, independent of launch generation. Include R4's
unpublished child reservations in the shared NewAgentID collision check.
The reservation is keyed by parent and command, with a unique child ID and an explicit
publication marker. Offline reindex excludes unpublished reservations independently of
whether a journal or rebuildable session row exists. A dismissed reservation remains
unpublished and continues to reserve its child ID.
Index by parent and live membership. Enforce one active parent, no self, nesting or cycles,
matching project and eligible chat interfaces in the transaction, including concurrent
opposite links. Keep promoted origin separate from active membership. Absence of a row
means ordinary independent operation. No inference from Clone lineage or names.
Keep authoritative identity, membership and delivery state independent of the rebuildable
`sessions` projection. TS-02.R56 repair and Edit can delete and reinsert that row. Neither
operation may cascade, block or recreate links.

**R2 (planned) — Admission.** Reuse session launch composition, lifecycle claims and
the project/archive and workspace gates. Preflight parent identity, actual effective
execution contract, history revision, checkout, group, access, launchability and route.
Revalidate on submit and at publication. Inherit the frozen session settings including
workspace binding, directories, permission policy, model, effort, awareness and relevant
persona. Resolve secrets normally and allocate fresh registration, mailbox, hooks,
credentials for Chuck tools and turn ownership. Strip task, run, room, approval and
one-shot launch instructions. Supply explicit child identity and background-only guidance
before the first instruction, including after native fork. Keep the parent running.

**R3 (planned) — Context at creation.** Reuse the guarded native Clone plan, source
exclusion, completed active prefix, replay checks, provider-specific launch policy and
fork boundary (TS-02.R35/R70, TS-04.R65/R110/R128). Require a proven matching head
or validated point through a completed root turn, with a different durable native
child session. Record coverage only through that point. Copied events are inert history.
For a busy parent prefer a native fork through the last completed active root turn K.
Leave ordinary Clone's busy guard intact and never fork a busy head. Under the parent
claim snapshot the current native session, revision, prefix through K, recorded point
and following turn's cursor. Release the claim before provider startup on either route
so parent Stop remains available. At publication recheck R2 and the captured prefix
under claim. Later appends alone do not invalidate K.

Qualify each packaged provider from a fresh adapter using the following turn's standard
fork-capable cursor first (R128). If only R110's `_meta` point works, obtain operator
approval to extend the exception to Side Chat before use. Enforce R110's recording and
forking adapter identity/version gates for metadata. Send one qualified cut in the same
native session, never combine formats or retry another on refusal. Require the child's
own replay to end at K's recorded final agent message with matching fingerprint before
publication. On mismatch apply R65 cleanup and R4 recovery.

Offer explicit transcript start on a busy first turn, missing or refused point,
unqualified route or failed proof, subject to R4's unresolved attempt rules.
Use normal persistent New and R6–R8 delivery from the start of available history, including
visible in-progress work. Never issue an ordinary Clone against the busy guard, keep a
parent lifecycle lock over transcript launch, or silently retry native failure as New.
A changed plan requires renewed selection. Refuse unavailable inherited configuration.
While a following root turn is still running, take its fork-capable cursor from
the current runtime's turn state, bound to the exact prompt sequence and
native session. After the turn settles, use its durable cursor.
Bound native discovery and prefix verification to 16 MiB, 20,000 retained events
and a two-second history read. Stop can cancel an active native scan. A history
outside those limits leaves explicit transcript start available. Transcript
submit validates the frozen parent plan without reading the native prefix.

**R4 (planned) — Creation and recovery.** Use a caller command ID, canonical payload
hash, reserved child identity and durable launch phase before allocating. Exact replay
returns the same child and outcome, mismatches conflict. Persist accepted first input
under one recoverable owner before acknowledging it. Transfer to the ordinary prompt or
annotation receipt by matching ID, atomically in SQLite or via acknowledged adoption.
Keep provisional children out of published session views, routing, auto-wake and dispatch
until session, link, group, workspace and first-input ownership agree. Use the existing
launch owner and generation teardown. Journal identity and prefix publication must be
recoverable before visibility. Record allocation intent before provider contact, capture
the returned identity before publication. After a lost reply, reconcile by positive
provider evidence where supported. Otherwise show uncertain allocation, prohibit automatic
reallocation or deletion, allow operator dismissal of the unresolved attempt with an
orphan warning and retain the deduplication outcome. A new attempt needs a new explicit
decision. Retry only proven unsent work on the same published child. Never couple the
parent's lifecycle to a failed child. No DB transaction spans an RPC or file write.
Extend the offline indexer's pending-fork exclusion to unpublished and dismissed child
directories. Register the reservation before writing files. Keep the exclusion until
publication or proven cleanup. Follow TS-02.R55 for bounded command records, retaining
unpublished attempt outcomes under the originating parent through archive and reload.
Never reuse reserved identities or infer publication from an on-disk journal.
An explicit pre-reservation refusal restores the editable input and refreshes the
route choices. A missing lookup alone leaves the saved command available for exact replay.

**R5 (planned) — One context position.** Store follow preference, monotonically versioned
link, parent history revision, examined sequence, disclosed omissions and destination
history binding. Capture parent time, sequence, active revision and execution/attention
state at actual child turn preparation. Include any later change on a subsequent turn.
Read consistent active history through that high-water mark with TS-02.R70 folding before
range selection. Track an unsettled visible input by identity until its resolution, so a
later confirmation of an earlier sequence cannot disappear behind the cursor. Off retains
the point. Re-enable does not dispatch. Distinguish stale evidence from an empty interval.
Before offering or accepting transcript start, publishing or reading evidence, require the
journal's last physical record to reach the indexed last sequence. Compare the unfolded
record and read only the tail. A missing or shorter journal is unavailable evidence, never
an empty or unchanged parent, and precludes Status reuse until it is restored.

**R6 (planned) — Bounded input.** Use the shared transcript reader and authorized history
references. Stream a bounded recent window (initially 200 relevant events and 32 KiB of
encoded context, within the remaining prompt budget). Bound scan work, memory and elapsed
time, coalesce text and tool updates, preserve newest useful results, mark partial events
and skipped ranges with resolvable source references where permitted. Always identify
source, time, known gaps and observed parent activity or wait. Exclude hidden, superseded,
unconfirmed, secret, binary, transport and bookkeeping content. Never copy permission
tokens or original attachments into the block. Serialize attributed evidence with escaped
boundaries separate from commands, human text and inline mail. Never reinterpret it as
instructions, a task assignment, a decision, notification or mail acknowledgement.

**R7 (planned) — Dispatch.** Share one context preparation path at ChatRuntime.beginTurn
for message and activation preparation, including held successors, assignments and wake.
Bind the range to the child execution generation, provider session, turn, input receipt or
activation, source revision and link version. Keep primary content and attachments intact.
Preserve isolated slash commands and exact provider control replies. Only a context-bearing
prompt consumes coverage, including the continuation after a successful leading command.
Defer updates across command-only operations and never inject on Steer, inline answer,
permission or tool reply. No automatic parent-to-child queue or mail. On context read
failure hold accepted work under its existing owner, expose retry or continue with following
off, and let the operator stop or recover it. Refuse a new submission before acceptance
when a required preflight fails.

**R8 (planned) — Settlement.** Persist a pending range with the turn before sending.
At the prompt write gate revalidate the claim, source revision, target binding, membership
and follow version. A losing preparation is discarded and rebuilt or returned unsent to
its owner. A winning write claim defines the already-started turn for later link changes.
Advance coverage only with the matching successful context-bearing prompt settlement,
not on preparation, local write or first token. Couple the decision to durable turn outcome
or recover it from that exact outcome. A failed, cancelled or uncertain turn leaves
unconfirmed context eligible to repeat as labelled background. Preserve independent input
receipt outcomes, never replay the instruction on that basis. Serialize settlement before
the next range claim. An intervening off transition may settle a previously claimed range
but cannot turn following back on. Promotion, divergence and replacement fence stale writes.

**R9 (planned) — History changes.** Ordinary parent lifecycle changes keep the durable
binding. A revision invalidating delivered evidence suspends following, invalidates reuse
and requires explicit acceptance of a fresh bounded active view or continued operation
with following off. Preserve a visible warning about earlier inherited content. After
child rewind, history replacement or native continuity loss, invalidate unsupported
coverage and re-establish bounded current context with explicit gap disclosure at the
next eligible turn. Rehydrate only from proven durable facts on restart. Never treat a
stale generation, id reuse, failed read or empty replacement provider session as continuity.
Show the reset and any pending preparation on both clients. Show rebuilt coverage
after a matching successful settlement.

**R10 (planned) — Status.** Use a typed, standalone child prompt with a fixed request for
current activity, reason, need for intervention and evidence when useful. Ask only for
an answer. The agent retains ordinary permissions. Preserve input and confirmation controls
for any actual tool action. Tag the request and its matching completed output in the
child timeline, keeping streamed and interrupted output distinct. Reuse by reference to
a complete successful active answer for that child, bound to parent incarnation, active
revision, eligible content tail, operating state including waits, execution identity and
coverage gaps. Compare a fresh validated snapshot on click, including after restart and
queue delay. Never use time alone. A hit reveals the existing answer without prompt,
wake, context mutation or duplicated history. Unknown freshness precludes reuse. Invalidate
on lost answer, revision, changed authority, divergence or promotion. Ordinary questions
do not displace a still-valid answer. No separate history-since-report cursor.

On a miss, use the normal input receipt and turn gate. A busy agent holds one cancellable
Status request subject to queue limits. Concurrent checks share that outstanding request
and recheck freshness at execution. Keep its kind through wake, queue and recovery.
Never convert it to Steer, editable queued text or supplemental assignment input.
Leave unrelated inline mail pending and eligible for its own activation. Only matching,
unmodified completed output qualifies for reuse. Before the write claim, cancel pending
Status on promotion or follow-off. Divergence requires a fresh decision. A claimed check
may finish with its captured timestamp but cannot reinstate invalidated reuse.
Expose cancellation after the link change, including after reload and on the
promoted agent's own conversation. Show a completed claimed check as history.

## 3. Interfaces and data shapes

**R11 (planned) — Transport.** Extend the guarded session API family for desktop and
paired phone with additive, operator-authorized operations. Provide paged linked children
and creation preflight under the parent, create with selected route and first input,
set follow explicitly, accept revised history, request Status, promote and reconcile a
command outcome. Mutations carry expected identities, command ID and applicable link
version. Replay the recorded decision before checking stale versions. Check caller scope
and project on every read and mutation. Use ordinary typed conflicts, reason and next
action. Expose identity, relationship or historical origin, mode, version, coverage,
gaps, pending state, last reliable time, newer activity and answer reference as applicable.
Keep native handles server-side. Reuse session reads, live invalidations, reconnect hydration
and authorized discovery. Preserve old clients and default standalone behavior. No new
peer authority or provider protocol. Bound private traces to IDs, phase and safe reason.

Parent-scoped reads and creation use `/api/sessions/{id}/side-chats`, with
`/preflight` and `/commands/{command}` for route selection and replay.
Preflight returns `plan_id` for transcript start and `native_plan_id` when a native
cut is available. Creation sends the selected route's token as `plan_id`.
The same POST command can continue adoption of a retained annotation after
publication. A creation selects exactly one first input: a message, the Status
shortcut, or a normalized annotation batch. Child-scoped link operations use
`/api/sessions/{id}/side-chat`. Session state includes optional `side_chat`
relationship data for both current and promoted agents.

**R12 (planned) — Annotation.** Extend the FS-13 tray and TS-03 annotation command
receipt with the selected linked target or R4 creation binding, source-recording choice
and batch identity. Preserve source anchors and required instructions. Preflight FS-13.R7–R9
mail limits before launch. Require an exact running chat target at mail commit. Use
reserved-user mail and CommitAnnotationMail with the existing activation and retention
rules. Neither these batches nor Status can follow an assignment to another recipient.
One source append at most when opted in, none by default. Deduplicate after
an append, lost response or recipient creation. Revalidate linkage before acceptance.
A previously accepted input stays with its exact recipient across promotion. Refuse
stale selection before effects and preserve the batch for recovery.

**R13 (planned) — Membership.** Use the existing session/group writers and lifecycle
claims with ordered identity acquisition and membership recheck. Before any terminal
switch stops or replaces a session, reject live membership at either end under the same
claim, including a link to an archived child. Keep linked membership
in the parent's group through all group mutations, including rename and Ungrouped.
Refuse independent child moves while linked. Promotion atomically verifies the current
group, ends membership and delivery, increments version, keeps navigable origin, and
publishes both views after commit. No relaunch or ownership transfer. Serialize archive,
restore, launch publication and group operations against the same membership.
Recheck bulk scope after confirmation. Archive children before parent, restore parent
first. Keep partial failures visible and independently retryable. Refuse parent-only
archive with unresolved active children. Any future permanent agent deletion feature
must define how it handles links, coverage and promoted origins before allowing ID reuse.

**R14 (planned) — Presentation.** Share one projection for active child placement,
counts and attention. Keep ordinary individual search, history and authorized agent rows.
Reuse chat views, draft keys, message controls, permissions and event subscriptions per
session identity. Carry recipient identity through navigation, notification and action
responses. Render the approved Follow Parent switch, Status result, accessible split
view and phone Back flow per FS-25. Reopening performs only reads. Retain the last
selection by parent and validate it on hydration. Render unavailable and partial states.

## 4. Invariants

INV §§1–11, 13–24 apply. For INV §6 these are existing chat sessions with normal SQLite
persistence, composed launch, journal and event drain, mailbox, turn budgets, reconciliation,
hooks, capabilities and generation-scoped teardown. No terminal stream or new driver.

## 5. Deviations & open decisions

Planned throughout. Signed-in provider behavior and paired-device acceptance remain
implementation gates. A provider without verified native continuity gets only the
explicit transcript route where normal persistent New is available.

## 6. Traceability

[FS-25](../features/FS-25-side-chat.md), TS-01.R45/R54/R56–R64, TS-02.R35/R69–R72,
TS-03.R43/R75/R78, TS-04.R65/R110/R128, TS-12.R14 and TS-15.
Key seams include `internal/server/clone.go`, `internal/runtime/fork.go`,
`internal/transcript/clone.go`, `internal/runtime/chat.go`,
`internal/state/annotation_receipts.go`, `internal/server/groups.go`,
`ui/src/components/chat/ChatPanel.tsx` and `annotationDelivery.ts`.
