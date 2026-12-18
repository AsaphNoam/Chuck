# Five-message chat queue

**State:** Waiting to start
**Why:** The operator asked to queue five follow-ups, collapse multiple pending messages, and
edit any pending message in place. Cancel, Stop and restart recovery, and editing while delivery
runs are confirmed.
**Relevant requirements:** FS-03.R132–R135, FS-22.R15, TS-01.R54, TS-02.R73, TS-03.R99,
TS-08.R186, TS-13.R34, INV §2/§4/§5/§8/§11/§14/§15/§16/§17/§19/§23.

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

## State and ownership

| State and event | Next state and durable owner | Observable result |
|---|---|---|
| Busy or older follow-up waiting → Send | Generation-bound pending receipt appended within capacity | One pending entry per accepted Send. A full queue refuses the new request and keeps its draft. |
| Pending → Save ahead of claim or withdrawal | Same pending receipt and position, with a new revision | Updated text and files. Lost response can replay the revision. |
| Pending → Withdraw | Released recovery receipt. Retire the server copy only after the issuing browser durably saves and acknowledges the exact text | Frees one slot. An attachment-bearing message remains available to recover. |
| Pending head → turn end or Cancel on a usable runtime | Receipt claimed by the successor turn through the existing gate | Oldest message starts one next turn. A competing edit or withdrawal reports a conflict. |
| Pending head → empty Steer | Claim keeps its slot through resolution. Definite refusal restores the same receipt at the head. No-consumption fallback transfers the claim to the next turn | Report actual steering outcome or refusal. Ambiguous consumption requires explicit recovery. |
| Claimed → history or provider admission definitely fails | Released or failed receipt for recovery. A blocker shared by the queue prevents further claims until it clears | Delivery error and an actionable recovery. A blocking runtime condition leaves later entries available to withdraw. |
| Claimed → provider handoff succeeds, fails ambiguously, or times out | Existing receipt/turn settlement records submission or uncertainty with available evidence | Sequence the original request ID once. An uncertain receipt offers manual resend with a duplicate warning. |
| Pending → quota blocks current generation | Pending receipts stay with the live generation. Quota continuation has priority | Waiting messages stay visible. Gate opening or continuation completion reconsiders the head. |
| Pending or claimed → Stop, archive, exit, replacement or dashboard restart | Pending entries release individually. Claims settle from provider-write and consumption evidence | Recover unsent entries explicitly. Interrupted possibly sent entries show uncertainty. A replacement or restart starts with an empty runnable queue. |
| Claimed or terminal → stale action or late callback | Receipt compare-and-set preserves the winning revision, claim or terminal outcome | Late work cannot change another entry or generation. An editor keeps its unsaved changes. |

## Waiting on

Nothing.
