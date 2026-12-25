# Share chat turn reservation and scope prompt authority

**State:** Waiting to start
**Why:** Give fresh reservations one owner and keep the previous prompt’s authority out of a waiting successor.
**Relevant requirements:** [TS-01.R65–R66](../specs/tech/TS-01-architecture.md#chat-turn-reservation-and-handoff)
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
| Terminal callbacks finish | Retire decision. Transfer to reserved Steer or eligible queue head, otherwise release. Receipt store owns waiting input | Reuse the reservation after confirmed no-consumption. A consumed or uncertain Steer cannot prompt again automatically. Keep quota hold, manual override and promoted refusal restoration |
| Stop or EOF | Existing process and turn owners under R42–R45. Receipt store owns recovery | Preserve completion’s claim and Stop’s final `done` fence. EOF respects delivered result. No successor on dead execution |
| Restart, replacement or late callback | Live reservations expire with execution. Existing receipt repair and feature owners recover durable work | No automatic replay from a reservation. Old waiters, replies and timers confer no authority on a new turn or launch |

## How we will know it works

Use temporary SQLite, fake ACP, barriers and independent frame, event and row assertions.
Extend `TestSteerPromptRequiredRunsAHostOwnedTurn` across the reserved interval and
actual start. Check busy eligibility, consumption and strict report acceptance separately.
Finish A, refuse B and verify `ContinueSettledChat` sees A. Prove exact receipt identity
and no extra sequence advance on transfer. Cover both reply orders and a newer Send.

Run both Go variants and focused race tests for queue, Steer, delivery faults, quota,
room ordering, Cancel escalation, claimed completion versus Stop and result before EOF
(FS-03.A32 Cancel handoff only, FS-03.A38, FS-03.A92). Check stale replies and durable
recovery under FS-03.R100, FS-03.R134 and FS-03.A102. A changed outcome or new wait
blocks that slice. Keep Stop finalizing during claimed settlement, exit during reservation
and a failed pending Steer receipt stranding a newer Send in separate reliability work.
Do not encode those observations as new contracts or change settlement precedence here.
