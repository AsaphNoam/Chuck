# Five-message chat queue

**State:** Waiting to start
**Why:** The operator asked to queue five follow-ups, collapse multiple pending messages, and
edit any pending message in place. Cancel, Stop and restart recovery, and editing while delivery
runs are confirmed.
**Relevant requirements:** FS-03.R132–R135/R100, FS-01.R43, FS-22.R15, TS-01.R54, TS-02.R73,
TS-03.R99, TS-08.R186, TS-13.R34, INV §2/§4/§5/§8/§9/§11/§14/§15/§16/§17/§18/§19/§20/§23.
**Design review:** CHAT-QUEUE-DESIGN-3 is closed. The revisions for -1, -2 and -4 that answer `9ba90320` await independent verification.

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
- Hold the writer before `writing` and read live history, the transcript API and search. The
  prompt must be absent and the row must show as sending. Kill Chuck there and verify that the
  receipt is released, the transcript has a `prompt_unsent` settlement and search never found
  the prompt. Kill it after the fake adapter receives the frame but before any reply. Verify that
  the receipt is `unknown`, the prompt stays in history and recovery warns. Apply the same checks
  to a direct Send on the shared path. Inject a fake-ACP `end_turn` result that carries quota
  failure metadata and no turn output. Verify `unknown`, the recovery offer and the source
  request ID on the quota episode. Start the head with **Send now** and inject the same result.
  The first reply reads `sent` (admitted). Replay of both the Send now request ID
  and the original Send must return `delivery_uncertain`. Kill Chuck, or fail the transcript
  append, after the `writing` commit and before `prompt_written`. After a crash, startup appends
  the marker, the prompt is visible and searchable, and the receipt is `unknown`. After a live
  append failure, the receipt is `released`, the event stays hidden and no frame reaches the
  fake adapter. Make the marker append report an uncertain sync with the marker on disk. Verify
  that no frame is sent, that replay, history, search and recovery all say unsent, and that
  startup appends `prompt_unsent` and removes the index entry. Fail only the marker's index write,
  then verify history shows the prompt and search finds it after a restart. Pause
  at the transport write slot for Send and Send now. Verify that the reply and replay say `sent`,
  that the prompt is visible, and that a frame-write failure then replays `delivery_uncertain`.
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

## Durable boundaries

| Boundary | Authoritative state | Readers see | Restart or replay reconciliation |
|---|---|---|---|
| Send accepted into the queue | Pending receipt and original-request evidence (one transaction) | Queue row; no history | Startup releases it for recovery; replay by original evidence (-3 closure) |
| Head claim (admission) | Receipt `claimed` and reserved turn | Reply `sent` (admitted). Row shows sending. Pending-write event hidden | Startup releases as unsent. Replay projects `released` |
| Possible write | Receipt `writing` with `index_pending`, then the marker must commit before any frame | After a committed marker: visible, indexed and the row retires. Search results are filtered by receipt | Startup appends a missing marker, settles `unknown`, and re-indexes an existing marker |
| Marker uncertain or not written | Receipt `released` with reason `unsent`. No frame is sent | Hidden even if the marker survived. Replay returns the released envelope. Recovery is offered | Startup appends `prompt_unsent`, removes any index entry and clears `index_pending` |
| Transport write | Receipt stays `writing`. A slot wait or frame error is treated as uncertain | Visible | Settles `unknown` |
| Settlement | Receipt `submitted` or `unknown` from the shared classifier and correlated output | Replay: `sent` or `delivery_uncertain` | Replay re-projects. History, search and recovery read the same receipt |
| Manual admission | Head receipt `manual_admission_request_id`, Send now admission row, episode cancel and bind | Reply `sent` when admitted, `held` while pending | Any gate release on a live generation runs it against the current or replacement episode. Cleared by the head claim. Released with entries |
| Draft handoff (server) | Per-withdrawal `withdrawing` receipt, token and lease | Excluded from recovery elsewhere | Exact-token acknowledgement replays success. Expiry or startup releases |
| Draft handoff (browser) | Per-agent record: `revision`, token-keyed slots, applied-transfer log and draft, written once under a Web Lock | Composer is republished only after a successful merge write | Every write merges unseen logged transfers after its baseline. Reload retries the acknowledgement and applies unlogged slots once |

## Traced sequences (`9ba90320`)

| Sequence | Resulting state | User-visible answer |
|---|---|---|
| Send or Send now, writer paused before the marker | `claimed` or `writing`, event hidden | Reply `sent` (admitted). History and search are empty. Replay `sent` |
| Same, then the marker append reports an uncertain sync | `released` (`unsent`). The marker may be on disk. No frame | Replay returns the released envelope. History and search are hidden by the receipt filter. Recovery is offered. After restart, `prompt_unsent` is appended and the index entry removed |
| Marker committed, index write fails, transport proceeds | `writing` then `submitted` or `unknown`. `index_pending` stays set | History shows the message. Search finds it after the startup re-index. Until then, the receipt filter keeps search consistent with the receipt |
| Paused at the transport write slot | `writing`, marker committed | Visible. Replay `sent`. A slot or frame failure settles `unknown`, and replay returns `delivery_uncertain` |
| Send now when the dispatcher has reserved the turn but `provider_started` has not committed | Episode cancelled. Pending admission on the head. `AdmitQuotaTurn` fails and the reservation is abandoned | Reply `held`. The head starts once at gate release |
| Send or Send now after `provider_started` | Pending admission on the head | Reply `held` or accepted. Exact hold, deferral or refusal releases the gate, and the head starts once |
| Admitted continuation hits quota again | `observeQuotaTx` writes a replacement episode. The pending admission stays on the head | At gate release, the replacement is cancelled as inactive and the head starts once |
| Tabs A and B share draft r0. A's acknowledgement is delayed, B applies (r1). A applies with unsaved text | r2 = A text, B text, A's live text. Log holds A and B | Reload shows both transfers once and A's text |
| Stale B autosaves after r2 | r3 = A's unseen transfer, then B's live text, which contains B's transfer | Both transfers stay once. Typed text follows last-writer |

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
| Claimed → history or provider admission definitely fails, Stop or fence before write | Released or failed receipt after a `prompt_unsent` settlement. A blocker shared by the queue prevents further claims until it clears | Delivery error and recovery as unsent. The prompt never appeared in history or search. Later entries remain available to withdraw. |
| Claimed → transport write begins | `writing` with `index_pending`, then a committed `prompt_written` marker before any frame. An uncertain or failed marker becomes `released` (`unsent`) with no frame | Committed: the prompt appears in history and search, and the row retires. Failed: hidden and offered for recovery. |
| Writing → correlated assistant output, tool call or permission request, or a classifier success | `submitted` | Sequence the original request ID once. |
| Writing → quota, typed terminal failure, error or unknown outcome without correlated output; timeout, exit or restart | `unknown`; quota evidence still names it | The prompt stays in history. Recovery offers resend with a duplicate warning. |
| Pending → quota blocks current generation | Pending receipts stay with the live generation. Quota continuation has priority | Waiting messages stay visible. Gate opening or continuation completion reconsiders the head. |
| Quota-blocked with pending entries → accepted Send or **Send now**, gate free | `RequestQuotaManualAdmission` cancels any inactive episode, binds and claims the head | The oldest message starts and a new one waits in order. |
| Same, but the gate is reserved by this generation's quota continuation (before or after `provider_started`) | Pending admission on the head receipt. Before `provider_started`, the episode is also cancelled | `held`. Every gate release on the live generation admits the head once against the current or replacement episode. |
| Pending → Stop, archive, exit, replacement or dashboard restart | Pending entries release individually. Startup releases `claimed` with unsent settlement and makes `writing` `unknown` | Recover unsent entries explicitly. A replacement or restart starts with an empty runnable queue. |
| Claimed or terminal → stale action or late callback | Receipt compare-and-set preserves the winning revision, claim or terminal outcome | Late work cannot change another entry or generation. An editor keeps its unsaved changes. |
| Accepted Send → replay after edit or pruning | Original-request evidence, independent of revision and files | Exact replay returns the original acceptance. A changed payload conflicts. |

## Waiting on

Nothing.
