# Five-message chat queue

**State:** Implemented 2026-12-19. Implementation review findings CHAT-QUEUE-1 through -4 and
the defects found by the independent fix check are repaired and verified. The native paired-device
gate in [ACCEPTANCE-GATES.md](../features/ACCEPTANCE-GATES.md) remains owed.
**Why:** The operator asked to queue five follow-ups, collapse multiple pending messages, and
edit any pending message in place. Cancel, Stop and restart recovery, and editing while delivery
runs are confirmed.
**Relevant requirements:** FS-03.R132–R135/R100, FS-01.R43, FS-22.R15, TS-01.R54, TS-02.R73,
TS-03.R99, TS-08.R186, TS-13.R34, INV §2/§4/§5/§8/§9/§11/§14/§15/§16/§17/§18/§19/§20/§23.
**Design review:** CHAT-QUEUE-DESIGN-1 through -4 are closed. The independent verification of
-4 against `e8d0231d` was committed in `e5642293`.

## Outcome

Send up to five follow-ups in order. Desktop and phone expose a disclosure at two or more
entries, with Edit and Withdraw available on each pending message.

## Included work

- Extend the existing runtime turn gate and input receipts. Reuse the prompt API, attachment
  validation, explicit recovery, and desktop/phone input-delivery seams. The provider still
  receives ordinary turns serially and the waiting-assignment queue retains its own continuation.
- Keep queue edits local until Save. Apply a revision only while the addressed entry is
  pending, and preserve the person's attempted edit if another action wins that entry.
- Extend existing operator commands and the paired-phone prompt allowlist as specified.

## How we will know it works

- FS-03.A102–A103 and FS-22.A12. Run fake-ACP/runtime and HTTP journeys for FIFO, capacity,
  replay, permissions, attachments, and independent recovery. Exercise the edit and withdraw
  paths through the built CLI and render the expanded, collapsed and conflict states on desktop
  and phone.
- Add barrier or fault-injection coverage for Save versus Send/Steer claim, stale withdrawal,
  Stop during provider admission, restart across the provider-write boundary, quota release, and
  callbacks from a replaced generation. Verify request identity through receipts and the
  transcript, including edit retries and two identical messages.
- Run the delivery traces below for direct Send and a queued head started by Send now. At the
  pre-marker, append-before-sync and write-slot barriers, read live history, reload through the
  transcript API and search for unique prompt text, including search snippets from adjacent
  messages. Verify admission and in-flight replay while the prompt is hidden. Inject sync
  failure with a readable marker, then separately close the transport after the marker commits
  and before `Call` registers. Verify unsent recovery and zero writer calls in both cases.
  Force a partial frame after `writing` and verify possible-delivery recovery. Restart on each
  side of the boundary. For Send now, check replay by both its ID and the original Send ID.
  Complete a frame and verify one visible prompt, including for a tail reader that advanced
  past the hidden event. Fail only indexing and verify restart restores the search entry.
  Inject a fake-ACP `end_turn` result with quota failure metadata and no turn output. Verify
  `unknown`, recovery and the source request ID on the episode. Both IDs replay
  `delivery_uncertain` after an initial admission reply.
- With Auto continue off, queue two messages and end a turn on quota. Then Send a third message.
  Repeat with **Send now** on a full queue on desktop and phone for an agent without steering.
  Verify that the head starts once under a manual binding and the episode is cancelled. The order
  and runtime generation must be unchanged. Race manual admission against a dispatcher claim
  before `provider_started` and verify that the dispatcher cannot start. Race it after
  `provider_started` where the attempt defers, holds or is refused without a turn end, and
  verify the head then starts once. Issue Send and Send now while the dispatcher holds the turn
  reservation, both before and after `provider_started` commits, on a runtime that stays live.
  Expect `held`, never `turn_active`. Before the commit, `AdmitQuotaTurn` must fail and the head
  must start at release. After it, the exact hold must release the gate and the head must start
  once. Let the admitted continuation hit quota again, so `observeQuotaTx` writes a replacement
  episode. Verify that the pending admission survives on the head, cancels the replacement at
  gate release, and starts the head once. Send now during an ordinary turn returns
  `turn_active`.
- After edits and pruning, replay original JSON and change its payload. Expect the original
  acceptance and a content conflict, as specified in FS-22.A12.
- Hold the handoff acknowledgement while a second device tries recovery, dismissal and Send, and
  expect `409 recovery_changed`. Then retry a lost acknowledgement, let the lease expire, restart,
  and send a late acknowledgement. Check one recoverable copy and an unchanged late draft. After
  a successful acknowledgement, reload before and after the single local apply write, with newer
  draft text typed. Verify one copy ahead of the newer text. Make the apply write fail and verify
  the slot survives and applies once later. Accept the first acknowledgement and delay its reply,
  withdraw a different row in a second tab, reload, and verify that both slots survive and each
  text applies once. Replay a DELETE reply for an applied token and verify no new slot. Fail
  autosave, type newer text, restore storage and complete a transfer. Verify that the withdrawn
  text precedes the newer live text, each once. Open two tabs on one draft and suppress storage
  events between them. Delay A's accepted acknowledgement reply, let B apply, then let A apply
  with unsaved text. Let stale B autosave once more, and reload. Verify that A's and B's texts
  each appear once and that the text saved last is kept.
- Delay acceptance of B's Send after B applied transfer X. Apply a new transfer Y during that
  delay. Let the Send settle, autosave stale A and reload. Check both when A had seen X and when
  it had never seen X. Y appears once with the last unsent edits. X stays gone when its DELETE
  reply replays. Check exact attribution by removing part of X before Send and typing an
  identical string as ordinary text. Only the captured X ranges are consumed. Run refusal and
  uncertain controls, including the desktop draft restoration path. Lose an accepted reply
  and retry the same Send. Fail B's cleanup write after acceptance and pause its retry. Save
  from A without first refreshing its live composer. Verify that A reads the shared reservation
  and exact receipt, X stays out, and Y and A's new edits survive reload. Repeat with the exact
  status read unavailable. Verify A can save unrelated text but cannot include the reserved
  ranges in Send. Restore status and verify cleanup once. Keep A open past pruning of X's
  exhausted log entry, leave Y newer than A's baseline, then autosave A before delivering any
  updates. Verify Y and A's edits survive reload, X stays absent and replaying X's old DELETE
  reply adds nothing. Fail the write-ahead snapshot transaction and assert zero POSTs.
- On desktop and paired phone, withdraw plain text X, paste 65 KiB of log text and attach
  a small valid PNG. Confirm the shared encoder rejects the final multipart `message`
  metadata before reserving X or issuing a POST. Reload, shorten the draft and Send once.
  Confirm X and its image are accepted once. Check exact-limit and one-byte-over encodings
  using multibyte text, escaped characters and file declarations. Check the JSON-only bound
  against the full encoded body.
- Bypass the local preflight in an HTTP fixture with a tracked POST. Drop the server's
  permanent oversize refusal before JSON decoding and reload. Exact status must find the
  refusal by the early ID, restore X once and allow one corrected Send with a new ID.
  Repeat at the paired-phone JSON guard. Race a refusal with an admission under the same
  ID and assert one durable decision. Interrupt the body before any bound is proven and
  lose that reply. Missing status keeps the reservation and permits only same-ID replay
  of the exact payload. Verify a later attempt-level error cannot undo an earlier admission.

## Durable boundaries

| Boundary | Authoritative state | Readers see | Restart or replay reconciliation |
|---|---|---|---|
| Send accepted into the queue | Pending receipt and original-request evidence (one transaction) | Queue row; no history | Startup releases it for recovery; replay by original evidence (-3 closure) |
| Head claim (admission) | Receipt `claimed` with `index_pending` and reserved turn | Reply `sent` (admitted). Row shows sending. Pending-write event hidden, including while the marker is appended and synced | Startup releases as unsent. Replay projects `released` |
| Possible write | Synced marker, then write slot and final checks, then pre-write hook commits `writing` | Live and reloaded history show the prompt and the row retires. Search may index it | Startup settles `unknown` and indexes the already committed marker if pending |
| Marker failure or definite pre-write refusal | Receipt `released` with reason `unsent`. Zero frame bytes | Hidden even if the marker survived. Replay returns the released envelope. Ordinary recovery is offered | Startup appends `prompt_unsent` if a marker exists, removes any index entry and clears `index_pending` |
| Partial frame or write error after the hook | Receipt settles `unknown` without consumption evidence | Visible in history, eligible for search, with a recovery warning | Replay returns `delivery_uncertain` |
| Settlement | Receipt `submitted` or `unknown` from the shared classifier and correlated output | Replay: `sent` or `delivery_uncertain` | Replay re-projects. History, search and recovery read the same receipt |
| Manual admission | Head receipt `manual_admission_request_id`, Send now admission row, episode cancel and bind | Reply `sent` when admitted, `held` while pending | Any gate release on a live generation runs it against the current or replacement episode. Cleared by the head claim. Released with entries |
| Draft handoff (server) | Per-withdrawal `withdrawing` receipt, token and lease | Excluded from recovery elsewhere | Exact-token acknowledgement replays success. Expiry or startup releases |
| Draft handoff (browser) | Per-agent IndexedDB transaction commits draft, slots, applied ranges and revision | Composer is republished after a successful merge | Reload retries acknowledgement and applies unlogged slots once |
| Send with transferred text | Shared snapshot reserves exact ranges before POST. The exact server receipt owns the admission decision | Pending ranges are held for that request across tabs. Unrelated edits and transfers can save | Accepted status triggers atomic subtraction and snapshot removal. Definite refusal releases the reservation. Unresolved status permits only an exact retry of the reserved payload |

## Traced sequences

| Sequence | Resulting state | User-visible answer |
|---|---|---|
| Send or Send now, paused before marker append, during sync, or at the transport slot | `claimed`. A marker line may already be readable | Reply and replay `sent` (admitted). History, transcript reload and search hide the message |
| Sync fails with readable marker, transport refuses before the hook, or Chuck crashes while `claimed` | `released` (`unsent`). No frame | Hidden throughout. Replay returns the released envelope and ordinary recovery. Restart records `prompt_unsent` if the marker line exists and removes any index entry |
| Hook commits, full frame completes and consumption is confirmed | `writing` then `submitted` | One visible and searchable prompt. Replay `sent`. No recovery offer |
| Hook commits, partial frame fails or Chuck crashes before settlement | `unknown` after settlement or startup repair | History keeps the prompt, search can find it and replay returns `delivery_uncertain`. Recovery warns |
| Hook commits but index write fails or is interrupted | `index_pending` stays set through settlement | History shows the prompt. Search finds it after startup reconciliation; the marker is already durable |
| Send now when the dispatcher has reserved the turn but `provider_started` has not committed | Episode cancelled. Pending admission on the head. `AdmitQuotaTurn` fails and the reservation is abandoned | Reply `held`. The head starts once at gate release |
| Send or Send now after `provider_started` | Pending admission on the head | Reply `held` or accepted. Exact hold, deferral or refusal releases the gate, and the head starts once |
| Admitted continuation hits quota again | `observeQuotaTx` writes a replacement episode. The pending admission stays on the head | At gate release, the replacement is cancelled as inactive and the head starts once |
| Tabs A and B share draft r0. A's acknowledgement is delayed, B applies (r1). A applies with unsaved text | r2 = A text, B text, A's live text. Log holds A and B | Reload shows both transfers once and A's text |
| Stale B autosaves after r2 | r3 = A's unseen transfer, then B's live text, which contains B's transfer | Both transfers stay once. Typed text follows last-writer |
| B submits X, then Y applies before the acceptance reply or replay | Shared snapshot reserves X. Accepted receipt authorizes subtraction of X's captured ranges. Y and newer edits survive | Stale A's autosave omits consumed X whether A saw it or not. Reload shows Y once, and X's DELETE reply replay does nothing |
| B submits only surviving fragments of X after editing | Accepted snapshot subtracts only those fragments. Omitted X ranges and any later transfer stay unconsumed | Stale saves cannot prepend or retain the consumed fragments. Identical ordinary text and unsent ranges keep their own ownership |
| B's cleanup write fails after acceptance. A saves while B is still blocked | A finds the pre-POST snapshot and reads the accepted receipt. A subtracts X in its own save | Reload keeps Y and A's edits. If A's status read fails, the reservation still prevents X from being drafted or sent |
| Exhausted X is pruned while A still shows X. Y is newer than A's baseline | X no longer has an available range. Y's unconsumed ranges and merge revision remain | A saves ordinary edits and Y once. X cannot reappear through the stale draft or an expired DELETE reply |
| B loses the response or is interrupted before POST | Exact receipt resolves accepted or refused. Missing evidence leaves the snapshot reserved | A can save unrelated text. Status or an explicit same-ID retry resolves the pending Send |
| B's tracked Send is definitively refused | The exact receipt records refusal. A transaction releases withheld ranges once | The draft becomes available for a new Send, with newer edits preserved |
| Final encoded payload fails a deterministic client limit | Draft and files remain in browser storage. No reservation or POST | The person shortens the draft and Sends once after reload |
| Size limit rejects a tracked POST before body decoding and the reply is lost | Authorized early ID names the same receipt. Terminal refusal fences that ID against admission | Exact lookup restores X once and a corrected Send uses a fresh ID |
| POST or reply is interrupted without durable refusal | The reservation remains in the shared snapshot. An absent receipt establishes no decision | Unrelated text stays editable. Status or exact replay can resolve the request |
| The originating draft is cleared or evicted while a Send is unresolved | The pending snapshot survives until settlement, scoped to its original draft identity | Late refusal leaves the replacement draft intact. Late acceptance can still clean up the original reservation |

## State and ownership

| State and event | Next state and durable owner | Observable result |
|---|---|---|
| Busy or older follow-up waiting → Send | Generation-bound pending receipt appended within capacity | One pending entry per accepted Send. A full queue refuses the new request and keeps its draft. |
| Pending → Save ahead of claim or withdrawal | Same pending receipt and position, with a new revision | Updated text and files. Lost response can replay the revision. |
| Pending → Withdraw (CLI, attachments, or no draft handoff) | Released recovery receipt | Frees one slot. The message is offered for recovery. |
| Pending → Withdraw with draft handoff | `withdrawing` receipt with handoff token and two-minute lease | Frees one slot. Other clients cannot recover, dismiss or resend it. |
| Withdrawing → acknowledgement with exact token (or its retry) | Dismissed, settled by that token | The issuing browser merges its slot once, with unseen logged transfers and its live text, in the write that logs the token. |
| Withdrawing → lease expiry, token release or restart | Released recovery receipt | Recovery is offered everywhere. A late acknowledgement gets `handoff_expired` and leaves the draft unchanged. |
| Pending head → turn end or Cancel on a usable runtime | Receipt claimed by the successor turn through the existing gate | Oldest message starts one next turn. A competing edit or withdrawal reports a conflict. |
| Pending head → empty Steer | Claim keeps its slot through resolution. Definite refusal restores the same receipt at the head. No-consumption fallback transfers the claim to the next turn | Report actual steering outcome or refusal. Ambiguous consumption requires explicit recovery. |
| Pending head → claim | `claimed` receipt fenced to generation, turn and revision, then a pending-write user event | Reply acknowledges admission (`sent`). The row shows as sending. History and search do not show the prompt yet. |
| Claimed → marker fails, transport refuses before the hook, or Stop or fence wins before write | `released` (`unsent`). A blocker shared by the queue prevents further claims until it clears | Ordinary unsent recovery, hidden from history and search. Later entries remain available to withdraw. |
| Claimed → transport write can begin | Marker synced, then pre-write hook commits `writing` against the exact claim | The prompt appears in history, becomes eligible for search, and retires its queue row. |
| Writing → correlated assistant output, tool call or permission request, or a classifier success | `submitted` | Sequence the original request ID once. |
| Writing → quota, typed terminal failure, error or unknown outcome without correlated output; timeout, exit or restart | `unknown`; quota evidence still names it | The prompt stays in history. Recovery offers resend with a duplicate warning. |
| Pending → quota blocks current generation | Pending receipts stay with the live generation. Quota continuation has priority | Waiting messages stay visible. Gate opening or continuation completion reconsiders the head. |
| Quota-blocked with pending entries → accepted Send or **Send now**, gate free | `RequestQuotaManualAdmission` cancels any inactive episode, binds and claims the head | The oldest message starts and a new one waits in order. |
| Same, but the gate is reserved by this generation's quota continuation (before or after `provider_started`) | Pending admission on the head receipt. Before `provider_started`, the episode is also cancelled | `held`. Every gate release on the live generation admits the head once against the current or replacement episode. |
| Pending → Stop, archive, exit, replacement or dashboard restart | Pending entries release individually. Startup releases `claimed` with unsent settlement and makes `writing` `unknown` | Recover unsent entries explicitly. A replacement or restart starts with an empty runnable queue. |
| Claimed or terminal → stale action or late callback | Receipt compare-and-set preserves the winning revision, claim or terminal outcome | Late work cannot change another entry or generation. An editor keeps its unsaved changes. |
| Accepted Send → replay after edit or pruning | Original-request evidence, independent of revision and files | Exact replay returns the original acceptance. A changed payload conflicts. |

## Waiting on

Independent review of the implementation range. Remaining acceptance variants are tracked in
[ACCEPTANCE-GATES.md](../features/ACCEPTANCE-GATES.md#five-message-chat-queue).
