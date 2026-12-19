# Five-message chat queue

**State:** Waiting to start
**Why:** The operator asked to queue five follow-ups, collapse multiple pending messages, and
edit any pending message in place. Cancel, Stop and restart recovery, and editing while delivery
runs are confirmed.
**Relevant requirements:** FS-03.R132–R135/R100, FS-01.R43, FS-22.R15, TS-01.R54, TS-02.R73,
TS-03.R99, TS-08.R186, TS-13.R34, INV §2/§4/§5/§8/§9/§11/§14/§15/§16/§17/§18/§19/§20/§23.
**Design review:** CHAT-QUEUE-DESIGN-3 is closed. The residual revisions for -1, -2 and -4 after `feb68b22` await independent verification.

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
  The first reply may read `sent` (handed to the provider). Replay of both the Send now request ID
  and the original Send must return `delivery_uncertain`. Kill Chuck, or fail the transcript
  append, after the `writing` commit and before `prompt_written`. After a crash, startup appends
  the marker, the prompt is visible and searchable, and the receipt is `unknown`. After a live
  append failure, the receipt is `released`, the event stays hidden and no frame reaches the
  fake adapter.
- With Auto continue off, queue two messages and end a turn on quota. Then Send a third message.
  Repeat with **Send now** on a full queue on desktop and phone for an agent without steering.
  Verify that the head starts once under a manual binding and the episode is cancelled. The order
  and runtime generation must be unchanged. Race manual admission against a dispatcher claim
  before `provider_started` and verify that the dispatcher cannot start. Race it after
  `provider_started` where the attempt defers, holds or is refused without a turn end, and
  verify the head then starts once. Hold after `provider_started` and before any frame while
  Send or Send now is pending. Verify the hold clears the token-bound mark in the same commit,
  the head starts once, and a second manual request against the held episode cancels and binds
  instead of re-marking. Also commit the manual request just after the hold and verify direct
  admission.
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
  text precedes the newer live text, each once.

## Durable boundaries

| Boundary | Authoritative state | Readers see | Restart or replay reconciliation |
|---|---|---|---|
| Send accepted into the queue | Pending receipt and original-request evidence (one transaction) | Queue row; no history | Startup releases it for recovery; replay by original evidence (-3 closure) |
| Head claim | Receipt `claimed` | Row shows sending; pending-write user event hidden from history, live stream and search | Startup releases as unsent and appends `prompt_unsent` idempotently |
| Possible write | Receipt `writing` commit, followed by the `prompt_written` marker | After the marker: visible, indexed, row retired | Missing marker appended at startup, then `unknown`. A live append failure releases before the write |
| Settlement | Receipt `submitted` or `unknown` from the shared classifier and correlated output | Reply/replay project current receipt: `sent` for writing/submitted, `delivery_uncertain` for unknown | Replay re-projects; never returns a stored first reply |
| Send now admission | `RequestQuotaManualAdmission`: episode cancel+bind, or token-bound mark; admission request ID recorded on head receipt | `sent`/`held`/`delivery_uncertain` projected from the head receipt | Mark cleared by the exact attempt's settling commit, by teardown or by startup. Replay finds the head receipt by admission request ID |
| Active continuation attempt | Episode `claimed` with its token and `provider_started` | Head waits; queue visible | Any settlement of that token consumes the mark and admits the head. A held episode with `provider_started` is not active |
| Draft handoff (server) | Per-withdrawal `withdrawing` receipt, token and lease | Excluded from recovery elsewhere | Exact-token acknowledgement replays success. Expiry or startup releases |
| Draft handoff (browser) | Per-agent draft record: token-keyed slots, applied set and draft, written once under a Web Lock | Composer updated only after the apply write | Reload retries the acknowledgement per slot and applies unapplied slots once. Live composer text is the merge base |

## State and ownership

| State and event | Next state and durable owner | Observable result |
|---|---|---|
| Busy or older follow-up waiting → Send | Generation-bound pending receipt appended within capacity | One pending entry per accepted Send. A full queue refuses the new request and keeps its draft. |
| Pending → Save ahead of claim or withdrawal | Same pending receipt and position, with a new revision | Updated text and files. Lost response can replay the revision. |
| Pending → Withdraw (CLI, attachments, or no draft handoff) | Released recovery receipt | Frees one slot. The message is offered for recovery. |
| Pending → Withdraw with draft handoff | `withdrawing` receipt with handoff token and two-minute lease | Frees one slot. Other clients cannot recover, dismiss or resend it. |
| Withdrawing → acknowledgement with exact token (or its retry) | Dismissed, settled by that token | The issuing browser applies its stored slot once, in the same local write that records the token as applied. |
| Withdrawing → lease expiry, token release or restart | Released recovery receipt | Recovery is offered everywhere. A late acknowledgement gets `handoff_expired` and leaves the draft unchanged. |
| Pending head → turn end or Cancel on a usable runtime | Receipt claimed by the successor turn through the existing gate | Oldest message starts one next turn. A competing edit or withdrawal reports a conflict. |
| Pending head → empty Steer | Claim keeps its slot through resolution. Definite refusal restores the same receipt at the head. No-consumption fallback transfers the claim to the next turn | Report actual steering outcome or refusal. Ambiguous consumption requires explicit recovery. |
| Pending head → claim | `claimed` receipt fenced to generation, turn and revision, then a pending-write user event | The row shows as sending. History and search do not show the prompt yet. |
| Claimed → history or provider admission definitely fails, Stop or fence before write | Released or failed receipt after a `prompt_unsent` settlement. A blocker shared by the queue prevents further claims until it clears | Delivery error and recovery as unsent. The prompt never appeared in history or search. Later entries remain available to withdraw. |
| Claimed → transport write begins | `writing` and a `prompt_written` marker, recorded before the write | The prompt appears in history and search, and the row retires. |
| Writing → correlated assistant output, tool call or permission request, or a classifier success | `submitted` | Sequence the original request ID once. |
| Writing → quota, typed terminal failure, error or unknown outcome without correlated output; timeout, exit or restart | `unknown`; quota evidence still names it | The prompt stays in history. Recovery offers resend with a duplicate warning. |
| Pending → quota blocks current generation | Pending receipts stay with the live generation. Quota continuation has priority | Waiting messages stay visible. Gate opening or continuation completion reconsiders the head. |
| Quota-blocked with pending entries → accepted Send or **Send now** on the idle head | `RequestQuotaManualAdmission` cancels any episode whose continuation has not reached `provider_started` and binds the head turn. The Send is appended within capacity | The oldest message starts and a new one waits in order. A full queue and agents without steering work through Send now. |
| Same, but a continuation has reached `provider_started` | `manual_admission_requested` mark only. The Send stays pending | The continuation runs. Its completion, deferral, hold or refusal re-enters the gate, which drains or manually admits the head. |
| Pending → Stop, archive, exit, replacement or dashboard restart | Pending entries release individually. Startup releases `claimed` with unsent settlement and makes `writing` `unknown` | Recover unsent entries explicitly. A replacement or restart starts with an empty runnable queue. |
| Claimed or terminal → stale action or late callback | Receipt compare-and-set preserves the winning revision, claim or terminal outcome | Late work cannot change another entry or generation. An editor keeps its unsaved changes. |
| Accepted Send → replay after edit or pruning | Original-request evidence, independent of revision and files | Exact replay returns the original acceptance. A changed payload conflicts. |

## Waiting on

Nothing.
