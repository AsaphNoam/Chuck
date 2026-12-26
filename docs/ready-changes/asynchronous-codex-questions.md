# Answer Codex questions while work continues

**State:** Implementation review closed after `5bad0be1` and `c17f9ac8`.
Signed-in Codex and physical phone push [acceptance](../features/ACCEPTANCE-GATES.md#other-gates)
remain open. The [handoff](../features/HANDOFF.md#active-change) records the verified pins.

**Why:** The operator wants to answer a running agent without pausing it or racing a timer.

**Relevant requirements:** [FS-03.R142–R143 and A111–A112](../specs/features/FS-03-chat.md),
[TS-04.R146–R147](../specs/tech/TS-04-integration-protocols.md),
[INV §§4–6, 8, 11, 15–20, 22–24](../features/INVARIANTS.md).

## Outcome

**Alex has a question** opens the exact card. The toast lasts three normal lifetimes
(currently 18 seconds). Async cards have no Chuck deadline. An idle answer requires
explicit follow-up consent.

## Included work

Support ordinary interactive Codex chats across desktop, paired phone, operator CLI
and API. Apply the notification change to blocking forms too. Preserve blocking
deadlines, managed and child refusal, native notification timing and privacy rules.
Extend the existing R97 question route and R120 input ownership under TS-04.R146–R147.

## State and ownership

| State and event | Next state and owner | Observable result |
|---|---|---|
| Verified live request commits | Active, session generation and journal | Card and one notification. Failed commit closes RPC without feedback or card. |
| Open, reload or time passes | Same session and journal | Pending even after five minutes. Toast can disappear independently. |
| Active, normal finish | Idle, same session | Follow-up action replaces active send. |
| Open, invalid answer or admission refused | Still open, same session | Preserve fields and explain refusal. No work starts. |
| Open, valid answer wins | Claimed, question-bound input receipt | Other clients cannot submit. Idle requires explicit consent. |
| Claimed, proven non-consumption or quota refusal | Refused receipt, reopen only if still current | Preserve draft and refresh action. No automatic fallback. |
| Claimed, injection or authorized prompt confirmed | Answered, receipt and transcript | One delivery. New turn supersedes sibling cards. |
| Open, Skip or provider withdrawal | Skipped or withdrawn, journal | No feedback. Other cards remain. |
| Open, another turn admitted | Superseded, journal | Old action disabled. |
| Open, Cancel, Stop, failed turn, restart or owner loss | Cancelled, journal or orphan fold | No restored waiter. Old callbacks cannot affect successors. |
| Claimed active answer, HTTP disconnect or original turn finishes after dispatch | Generation-owned dispatch remains until peer settlement or retirement | Successor admission waits. Queued input keeps its owner. |
| Claimed, proven refusal before dispatch | Receipt settles and releases admission fence | A normally finished turn's current card offers explicit follow-up. |
| Claimed, ambiguous write, loss or 30-second dispatch deadline | Receipt records uncertainty and fences native session reuse through verified retirement | Stop uses bounded teardown. If retirement cannot be proved, same-session reuse stays refused. No replay. |

## How we will know it works

Run FS-03.A111–A112, the existing blocking form suite and the pinned adapter contract
test. Exercise the real bundled Codex adapter with a running search and idle follow-up.
Use the real bundled adapter steering queue and stub app-server to force both
disconnects, normal completion, competing successor admission, and Stop. Verify
the native target and payload, with a disabled-gate control that delivers to the
successor. Exercise pre-write completion, timeout, failed retirement, restart and
safe reuse. Check generic recovery listing and
exact-ID claims during dispatch, after refusal and after restart. Neither can retrieve
or reissue an answer. Verify blank and partial multi-question forms, touch and keyboard
navigation, two cards for one agent, muted notifications and private push content.
