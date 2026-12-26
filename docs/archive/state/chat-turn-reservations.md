# Share chat turn reservation and scope prompt authority

**State:** Implementation review closed for `2b579996^..328d7c32`.
[TURN-RESET-1](../../features/HANDOFF.md#review-findings) closed after independent
verification of `2e5bdbf2`. Focused checks passed. Both Go variants, spec checks
and the build passed on `4472eaae` plus the scoped R79 and TURN-RESET-1 patches.
Evidence is in project resources under `r79-room-capture/combined-4472eaae/`.
Separate reliability work (EXEC-12, OUTCOME-7 and STEER-HOLD-6) remains in
[ideas](../../ideas.md).
**Why:** Give fresh reservations one owner and keep the previous prompt’s authority out of a waiting successor.
**Relevant requirements:** [TS-01.R65–R66](../../specs/tech/TS-01-architecture.md#chat-turn-reservation-and-handoff)
under TS-01.R42–R45, TS-01.R54, TS-02.R67, TS-02.R73,
FS-01.R6–R7, FS-03.R9, R49 (Cancel handoff), R50, R56, R100, R117–R118, R132–R134, INV §§5, 15, 17, 19, 20, 23.

## Outcome and slices

Keep the existing locks. The trial removed one of six phase fields without replacing it.
The last settled turn can differ from the latest reservation, and making Stop wait for
settlement changed observable results. Keep arbitration separate.

1. Pin the transitions below in runtime tests first. In `chat.go` and `chat_queue.go`
   share fresh reservation and abandonment under the existing lock. Replace the three
   fresh installation sequences and four paired refusal clears. Keep the locked Edit
   recheck, exact queue claim, pending manual admission and Steer restoration paths.
2. Remove `begunTurnID` and all its readers together. Scope `promptDecided` to its
   execution, including the strict report check in `antigravity_chat.go`. Keep
   `settledTurnID`, both waits and existing process fences. Delete superseded writes.
   Neither slice moves process lifetime, provider interpretation or feature effects.
   No schema, protocol, UI or retention change.

## State and ownership

| State and event | Next state and owner | Observable result |
|---|---|---|
| Free gate or eligible handoff, fresh claim | Reserved by generation and turn. SQLite owns any exact request claim | One ID. A reservation alone cannot prove delivery or authorize a report |
| Claim fails or preparation refuses | No fresh queue reservation on failed claim. Abandon an installed reservation under its existing guard. Close any matching open row by R45. Receipt store retains disposition | No provider send. Recover definite non-write. Keep previous settled ID for continuation and existing pending-manual exception |
| Final begin check passes | Begun with its own decision. Turn budget and receipt retain separate evidence | Live activity can update busy under existing guards. Keep correlated output and successful result evidence distinct from admission. Uncertain writing commit keeps the gate fenced pending resolution |
| Cancel or grace expires | Exact turn retains ownership through result or interruption | Honor accepted Cancel, including before write. A stale escalation cannot affect the successor |
| Result or call failure claims settlement | Prompt owns ending. SQLite owns receipt, quota, turn and status under their existing rules | Preserve quota short-circuit and mail ordering. Failed normal end write reports an error and still permits boundary and handoff. Seal applicable room before successor |
| Terminal callbacks finish | Retire decision. Transfer the gate to a reserved Steer or eligible queue head, otherwise release. Receipt store owns waiting input | A consumed or uncertain Steer cannot prompt again automatically. Keep quota hold, manual override and promoted refusal restoration |
| `promptRequired` for the reserved Steer | Same input takes the ordinary prompt path with its original claim and turn ID | Carry the accepted Cancel through the pre-write guard and settle that claim unsent if cancelled |
| Steer reservation ends and a different queue entry is eligible | Keep the gate held. Claim the exact queue head under a prospective fresh turn ID and install it under the turn lock after a usable claim | The predecessor's Cancel and grace timer lose authority over the new turn. Drain an in-flight Cancel write before submitting the successor to the provider session |
| Stop or EOF | Existing process and turn owners under R42–R45. Receipt store owns recovery | Preserve completion’s claim and Stop’s final `done` fence. EOF respects delivered result. No successor on dead execution |
| Restart, replacement or late callback | Live reservations expire with execution. Existing receipt repair and feature owners recover durable work | No automatic replay from a reservation. Old waiters, replies and timers confer no authority on a new turn or launch |

## How we will know it works

Use temporary SQLite, fake ACP, barriers and independent frame, event and row assertions.
Extend `TestSteerPromptRequiredRunsAHostOwnedTurn` across the reserved interval and
actual start. Check busy eligibility, consumption and strict report acceptance separately.
Finish A, refuse B and verify `ContinueSettledChat` sees A. Cover both Steer reply orders
relative to predecessor settlement. Assert exact receipt identity and no extra sequence
advance when `promptRequired` continues the same input. Assert one sequence advance on a
successful claim for a different queue entry and none when an eligible claim cannot be made.

Use the real Cancel and Send entry points while a consumed Steer acknowledgement is held
past predecessor settlement. Cancel the reservation, queue a new Send, then release the
acknowledgement. Hold the successor active across the old Cancel deadline, and separately
delay the old Cancel write across the handoff. Assert provider prompt count and order,
the queued Send's durable `submitted` receipt after settlement, and no stale provider Cancel
or SIGINT interrupting that prompt. Repeat with a receipt-bearing `SteerMessage` or promoted
head and a `promptRequired` reply. Assert zero ordinary prompt writes for the cancelled
Steer, its exact durable receipt released as unsent after settlement, and exactly one prompt
for the queued Send. Use the existing reproduction to confirm the delivery assertions fail
when reservations are reused across requests.

Run both Go variants and focused race tests for queue, Steer, delivery faults, quota,
room ordering, Cancel escalation, claimed completion versus Stop and result before EOF
(FS-03.A32 Cancel handoff only, FS-03.A38, FS-03.A92). Check stale replies and durable
recovery under FS-03.R100, FS-03.R134 and FS-03.A102. A changed outcome or new wait
blocks that slice. Keep Stop finalizing during claimed settlement, exit during reservation
and a failed pending Steer receipt stranding a newer Send in separate reliability work.
Do not encode those observations as new contracts or change settlement precedence here.
