# TS-16 — Follow-ups

**Status:** Partial
**Code:** `internal/state/follow_ups.go`, `internal/state/follow_up_revisits.go`, `internal/server/follow_ups.go`, `internal/server/follow_up_handlers.go`, `internal/server/follow_up_revisits.go`, `internal/messaging/follow_up_tools.go`, `internal/cli/operator_follow_ups.go`, `ui/src/features/followUps/`, `ui/src/api/followUps.ts`
**Product:** [FS-23](../features/FS-23-follow-ups.md)

## 1. Boundary and existing architecture

Follow-ups are retained project records. They reuse SQLite state, retained conversation/source
navigation, existing agent authorization and annotation delivery. They are not tasks, assignments,
mail or pipeline runs. R1–R8 are implemented: storage, the scoped service and its HTTP, CLI and
agent-tool transports, and formulation. R9–R11 are implemented: desktop capture, views and
revisit through a collection-scoped server receipt (§7).

The shipped configuration addresses projects by JSON filename stem (`internal/config/projects.go`),
and agents/history retain a project string. Timestamp-generated slugs reduce collisions but do not
prove identity after removal/recreation. Annotation delivery already has command receipts,
payload hashes, atomic peer-mail effects and explicit uncertainty before external self-prompt
effects (`internal/state/annotation_receipts.go`). Its UI preserves a launched recipient for retry
(`ui/src/components/chat/annotationDelivery.ts`). These are integration points, not evidence that
follow-up capture or mixed-origin revisit already exists.

## 2. Identity, retention and records

**R1 — Retained project binding.** Persist an opaque project-history identity for the
follow-up collection, independent of display name, checkout path and reusable configuration slug.
Bind origins and callers to that identity, retaining the binding and a display snapshot when the
project definition is removed. Ordinary rename, restart, agent stop and archive preserve it;
a new definition does not acquire an old collection merely by presenting its slug. Existing
origins require an explicit, conservative migration binding supported by retained history; do not
infer ambiguous legacy membership from slug equality alone. Carry a persisted incarnation token
in active project configuration so a removal/recreation outside the running server is detectable;
a missing or mismatching token after a collection has been established does not silently restore
authority. Allocate a binding on first use under the existing config write lock, using the
same persisted token on retries. A legacy origin with no competing retained collection can
join the current binding when the operator first captures from that identified chat. An
ambiguous archived origin stays available to the local operator by origin ID but cannot confer
project-wide agent access. This is a follow-up/history
binding extension, not a project-wide identity rewrite.

**R2 — Canonical storage.** Store collections, items, evidence and mutation receipts in
the existing state SQLite database with forward migrations. Each item has a stable opaque ID,
project-history ID, immutable originating agent/conversation identity and display snapshot,
creation/update timestamps, monotonically increasing revision, open/resolved state, title and
description. Retain the original submitted material separately from generated/editable prose:
selection, copied annotation instruction, optional capture instructions or standalone thought,
and ordered labeled source records. No foreign-key cascade from active project definitions,
agents or runtime sessions may delete these retained records. Resolved items remain readable and
reopenable; no implicit expiry or automatic source transcript deletion is introduced.

**R3 — Evidence is a snapshot plus locator.** Each source contains its own stable ID,
label, saved exact excerpt and source-qualified locator: originating agent and conversation/revision
plus event sequence/passage or authorized file identity/path and selected range, as applicable.
Copy an annotation without consuming or modifying its draft. Adding a source preserves the
original capture and origin and checks same-project membership before committing. Capture-size
limits reject an oversized submission before saving rather than silently truncating exact input.
Opening retained source navigation is read-only and never launches/resumes an agent. Missing,
changed, ambiguous or inaccessible live sources produce an explicit fallback with saved evidence;
do not claim an exact match from stale line numbers or fuzzy text alone.

## 3. Service and request contracts

**R4 — One scoped service.** Desktop HTTP handlers, operator CLI and agent tools call
the same follow-up service for list, get, create, edit, append-source, resolve and reopen. Resolve
the authenticated caller's project-history authority on every operation, including source
retrieval and attempts to guess item IDs. Agent scope comes from server-retained caller identity,
not a caller-supplied project string; context-reference grants do not grant mutation authority.
Operator retained-history access uses the explicit history identity when no active definition
exists. The operator discovers those identities without a saved ID: an operator-only collection
listing returns every retained collection with its opaque ID, project slug and title snapshot,
creation time, whether it is the active definition's incarnation, and its open and total item
counts. Agents have no listing; each stays confined to its own collection. Lists accept status and optional origin filters, bounded pagination and stable ordering;
counts and list entries derive from the same canonical records. List entries are a bounded
projection: at most a fixed number of sources per item, excerpts shortened and marked, and the
item's source total, read for the whole page at once through an indexed source range, so appended
sources grow neither a page nor the rows its read visits. The desktop reads the full item to show
the remaining sources. A list read may select at most 50 exact items; clients follow formulation
progress by rotating such selections over the formulating items they show, instead of re-reading
every loaded page. Full-item reads return evidence,
revision, state and generation state. No management operation wakes an agent, writes a chat event
or injects prompt context. Agent tools are discoverable operations, without standing generation
instructions. CLI supports structured input/output and nonzero conflict/authorization failures
under FS-22's existing conventions.

**R5 — Versioned mutations and idempotency.** Create includes `request_id`, explicit
origin identity, capture material and sources; agent create additionally supplies finished title
and description and bypasses generation. An operator project-wide create instead names the
active project with an empty origin and supplies a finished title and optional description; it
bypasses generation, stores an empty origin, and Retry refuses it. An operator create from the
project view names both the active project and the chosen chat; admission replays a committed
receipt first, then requires that chat to be unarchived, running and bound to that project's
current collection. Direct chat capture names only its origin and is not narrowed. Edit, append-source, resolve and reopen include
`request_id` and `expected_revision`. Persist a caller/project/operation-scoped receipt and a
normalized payload hash in the same transaction as the mutation. Identical replay returns the
canonical result without another item/source/transition; changed payload under the same key
returns conflict. Check the receipt before treating a successful replay's old revision as stale.
A stale first mutation returns conflict with the current authorized item; never silently merge
or overwrite. Validate references and authority before any effect. Return typed validation,
not-found/unauthorized, version-conflict and retryable-failure outcomes through each transport.

**R6 — Immediate durable capture.** Commit the item, exact input, source snapshots,
capture receipt and pending generation state together before invoking generation. Return its ID,
revision and usable submitted-material representation immediately. Successful capture is separate
from successful formulation. Both desktop projections reconcile by canonical item ID and project
scope after mutation/reload; count only open items, including pending/failed formulations. Failed
save preserves the local input and stable request ID for retry. No generation failure removes or
duplicates a saved item. A capture that adds a source keeps the chosen item and the revision it
was chosen from, even after that item leaves the loaded open list. If the item changed or closed
in the meantime, report the conflict and keep the capture. The capture never becomes a new item
by fallback.

## 4. Contextual formulation

**R7 — Consumer-owned attempts.** Use TS-15's contextual-sidecar runtime for a bounded
title/description formulation from the origin conversation and pinned capture (TS-15.R1/R7–R9). The follow-up
consumer owns durable pending/running/failed/completed generation metadata, attempt identity,
submitted request, expected revision and terminal error. Runtime execution is isolated and
transient; do not build another durable job/task engine. Pin the source conversation/revision and
the context boundary when preparing each invocation, allowing intervening discussion through that
boundary without changing the saved capture. Later ordinary chat turns never enqueue refreshes.
On restart, reconcile an interrupted attempt into a usable retry state rather than claiming an
in-memory execution survived. Retry targets the existing item with a fresh attempt and explicitly
prepared context, preserving all original inputs.
Only one worker atomically claims a pending item before provider admission. Enforce finite
host and per-origin concurrency and a bounded wait; a pending capture survives a saturated
worker pool. On startup dispatch still-pending items, while a previously claimed attempt
becomes interrupted and explicitly retryable. Retry deduplicates by request ID.
While Chuck runs, an attempt whose worker ended without recording its outcome also becomes
interrupted and explicitly retryable, without another model request. A pending item that cannot
be read or claimed is reported and does not hold back the items after it.

**R8 — Guarded result application.** Accept only the typed terminal title/description
result for the matching item and current attempt. Apply it transactionally only while the item
remains open, its revision matches the attempt's expected revision, and its context has not
been cancelled or reached its deadline while waiting to publish. Any explicit human/agent
edit, source change, resolve or reopen invalidates an older result. Settle the attempt as
superseded in the mutation transaction, revoke retrieval, and dispose the child. Show the
current prose or retained raw capture immediately; an open raw capture can be retried manually.
Losing this check is a stale
outcome, never an overwrite or reopen. Invalid/provider-failed/unavailable generation leaves
submitted material and manual editing available with a retryable error; agent-authored finished
items require no sidecar. Consumer authorization and result validation remain authoritative even
when model output requests other actions.

## 5. Revisit and desktop integration

**R9 — Desktop capture and views.** Integrate with the existing chat file viewer and
project surface as FS-23 specifies, including a persistent zero-count tab, origin-grouped project
view, keyboard capture and an annotation-style interactive menu. Standalone project capture
requires an explicitly chosen running origin or project-wide attribution unless invoked inside a
known origin group. The active project's list response carries `origin_agents`, the unarchived
chats bound to its current collection; the view offers only those that are running, so a same-slug
chat from a replaced definition is never offered. If a chosen or group chat stops or leaves that
roster while its form is open, the form says so, keeps the text and refuses to save until the
operator chooses an eligible attribution. Keep selected
material, optional input and save/retry state with the owning draft, independent of the list
projection, so a group's draft outlives its last open item; dismissal creates nothing.
A pending tray annotation opens the same menu from its excerpt, by pointer or context-menu key,
and copies its excerpt, anchor and instructions without sending or removing the draft. The initial implementation covers desktop capture, browsing, management and revisit. Phone
presentation, touch capture and phone acceptance are outside this delivery; existing phone
annotation behavior remains governed by FS-13/FS-20.

**R10 — Explicit same-project revisit.** Revisit snapshots selected item IDs/revisions,
their prose and source links plus optional instructions into an annotation-style draft. Validate
one explicitly chosen eligible recipient in the same retained project binding. Offer source-agent
delivery only when the selection has one unambiguous eligible origin; multi-origin selections and
project-wide items require an explicit single recipient. Reuse existing annotation send/hold/steer/wake eligibility
rules for the chosen recipient and the normal annotation New agent launch step, keeping project
binding fixed. Never open a task creation form or create a task as a side effect. Unavailable or
archived origins remain browsable and permit another/new eligible recipient.

The delivered payload is a bounded representation, not the full records. It carries each
item's ID, revision, status, title and origin, then its description, pinned excerpt and source
locators, clipped and marked where clipped, and the optional instructions. Recipients read full
items and evidence through the follow-up tools, which their same-collection membership authorizes.
Admission caps the selection at 20 items and the instructions at 2,000 characters. Every
selection that passes admission fits the 8,000-byte annotation mail budget, because only the
optional parts are clipped. A selection is refused before launch or delivery if its fixed
content and a visible omission marker for each clipped item cannot fit. The refusal is editable
and names the remedy.

**R11 — One revisit receipt and effect.** Expose validation and send operations over
the canonical service with `request_id`, selected item IDs/expected revisions, target and optional
instructions. Check all selected records and sources before launch or delivery; conflict preserves
the draft for review. The receipt transaction rechecks every expected revision, so an edit or
formulation that commits after review refuses the command with no receipt or effect. The conflict
returns the current items, and the composer then shows and sends their current revisions. A
request whose receipt exists is answered from that receipt before current admission is checked.
The original request therefore replays its recorded outcome after the items or recipient change.
The collection-scoped receipt is the command's owner. State reserves the New agent identity
inside the receipt transaction, after replay, overlap and revision checks. The shared agent-ID
allocator excludes identities held by unsettled New agent receipts. The receipt holds the launch
settings. A replay may start the reserved ID if no agent row exists. A persisted launch
confirmation requires post-handshake evidence for the reserved ID and its launch generation.
An identity without that evidence leaves an uncertain receipt. A launch still in flight refuses the
replay. Launch and delivery to a new agent both require the accepted project incarnation.
The composer saves the submitted request identity before sending and can fetch that exact receipt,
including a terminal outcome, after a lost response or browser/server reload. The collection also
lists unsettled receipts for recovery without the saved identity. Reopening Revisit shows the recorded
recipient and state. From there the operator can retry the recorded command, discard it deliberately,
or acknowledge a terminal outcome before composing again. Admission atomically excludes overlapping
unsettled commands independently of the recovery listing window. Discarding never stops or removes a launched
agent. Freeze the accepted selection/payload and chosen recipient behind one
receipt; retries reuse the annotation receipt/effect machinery rather than splitting a mixed-origin
selection into independent per-origin sends. Extend that machinery with a project-scoped command
owner where needed instead of inventing a synthetic originating chat or parallel mailbox. Preserve
the command-to-reserved-agent identity durably before attempting New agent launch, and recover
launch status by that identity after a crash or lost response. A retry reuses that identity;
uncertain launch never authorizes launching a second agent. Preserve the launched recipient
before delivery; retry never launches another recipient. Keep uncertain
external effects explicit and reconcile them before replay.
A source delivery whose outcome was lost is reconciled from the chat-input receipt the recipient accepted.
This includes input that assignment handoff later moved to another agent. The ordinary chat-input
recovery rule classifies it, and a retry never admits an accepted prompt again. Discard refuses
while the command is active. For a stranded source send, it checks the same input receipt under
the command claim without dispatching. Confirmed acceptance settles as delivered with the
original effect ID and is shown as delivery in the composer. An unconfirmed command settles as
discarded. Either terminal outcome frees overlapping selections. Read or settlement failures
surface to the caller. Cancelling launch preserves selection and instructions. Delivery and later
recipient replies never change follow-up status or prose.

## 6. Verification

**R12 (planned) — Required evidence.** Verify SQLite restart/retention and mutation replay,
same-key/different-payload conflict, concurrent revision edits, delayed generation after edit or
resolve/reopen, interrupted attempts and manual/agent create without a provider. Verify project
delete/recreate with the same slug, missing incarnation tokens, unauthorized ID/source access and
ambiguous legacy binding. Exercise mixed-origin same-project revisit, failed delivery after launch,
lost acknowledgements and uncertain self delivery with exactly one known effect. Verify discard
of stranded source sends with and without accepted input, live-send exclusion, and settlement
write failure. Desktop rendered journeys must cover zero-file/zero-count capture, menu
cancellation and keyboard focus, held
generation/reload, cross-view count agreement, retained archived-source fallback, launch cancellation
and retry, and no task form. Trace these checks to FS-23.A1–A4 and the applicable invariant classes.

The fixture-backed rendered desktop journeys passed on `81652887` in Chromium with fake ACP.
The handoff records the A1–A4 evidence and the separate verification still due.

## 7. Deviations & open decisions

- R1 binding: the project definition carries `follow_up_token`, minted under `configMu` on
  first use and preserved by project edits. Launch binds each new agent to its project's
  active collection, so a replacement project's agents join the new incarnation whenever
  they first use follow-ups. An unbound agent predates launch-time binding. It joins the
  active collection only when its slug never had another collection; otherwise it is
  refused as an ambiguous origin. The operator reads a removed definition's retained
  collection by `collection` ID.
- R7 bounds: two concurrent formulations per host and one per origin. Both routes receive
  saved source snapshots with their locators, including added sources on Retry. The sources
  share up to 48 KiB of input after the original capture, with explicit clipping. Both routes
  also receive bounded excerpts from the pin onward and from recent turns, rendered by
  `contextref` (32 KiB pages). When the origin has a transcript, the attempt also gets the
  attempt-scoped retrieval tools over the prefix frozen at admission (TS-15.R4/R5);
  resolving or superseding the item revokes them at once (R8). The worker registers
  cancellation only while its durable claim is current, before opening retrieval or
  starting temporary execution.
- R10/R11: `POST /api/follow-ups/revisits` owns the command. Its receipt is a
  `follow_up_revisits` row keyed by collection and request ID, holding the frozen payload, the
  target and any reserved agent. Source delivery uses the annotation self-prompt path, so it
  sends, holds behind a running turn or wakes the source; Steer is not offered. Before the prompt
  call, the receipt is marked uncertain, so a crash never replays a prompt that may have landed.
  Another-agent and New-agent delivery commit the peer mail and the receipt in one transaction.
  `GET /api/follow-ups/revisits` lists the unsettled receipts, and `DELETE` discards one.
- R4 discovery: `GET /api/follow-ups/collections` and `chuck follow-up collections`. The desktop
  Archive page lists collections that are no longer active and opens them by ID.
- R9 capture adds a selection to an existing open item through `add_sources`. The Follow-ups
  routes are denied on the remote listener (desktop-only delivery).
- R3 locators: admission stamps a transcript source with its chat's conversation revision and a
  file source with its path resolved against that chat's workspace. A saved end of zero is a
  single-event range; a malformed range is kept and never matches. `GET /api/follow-ups/{id}/sources/{source}/match` is the shared navigation
  check. It reports `exact` only when both saved endpoints are present, no event in the range was
  hidden by an Edit and the revision has not moved behind the saved one. Otherwise it reports
  `superseded` or `missing`. A file reports `moved` when its path now resolves to another file,
  or `unverified` when its lines are left to the reader's unique excerpt match. The active and
  archived readers reveal a passage only on `exact` at the saved start event; otherwise they show
  the saved excerpt.

## 8. Traceability

Planned anchors are `internal/state` migrations and transactions; `internal/server` scoped service,
HTTP and action adapters; `internal/cli` operator commands; desktop file-viewer/project surfaces;
annotation navigation and delivery helpers; and TS-15's sidecar runtime. Exact route/tool spellings
are implementation choices, but must expose the request and authorization contracts above.

- R7 lost outcomes and refused claims: `TestLostFormulationOutcomeBecomesRetryable`,
  `TestAbandonedFormulationKeepsNewerWork` and `TestRefusedFormulationClaimsDoNotPinQueue`.
- R7 restart recovery: `TestFollowUpStartupPreservesCaptureThroughInterruptedRetry` covers
  retained evidence and fresh Retry authority. `TestFollowUpStartupRetriesInterruptedRecoveryAfterWriteLock`
  holds a competing SQLite write lock through the first fence attempt, then verifies that the
  old claim becomes retryable and only the pending capture sends a provider prompt.
