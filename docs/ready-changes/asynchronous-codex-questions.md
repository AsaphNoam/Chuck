# Answer Codex questions while work continues

**State:** Waiting to start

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
| Claimed, interruption or lost acknowledgment | Receipt governs, cancelled before dispatch, confirmed if proven, otherwise unknown | No replay. Late callbacks cannot target a new owner. |

## How we will know it works

Run FS-03.A111–A112, the existing blocking form suite and the pinned adapter contract
test. Exercise the real bundled Codex adapter with a running search and idle follow-up.
Race shutdown and settlement against dispatch. Check generic recovery listing and
exact-ID claims during dispatch, after refusal and after restart. Neither can retrieve
or reissue an answer. Verify blank and partial multi-question forms, touch and keyboard
navigation, two cards for one agent, muted notifications and private push content.
