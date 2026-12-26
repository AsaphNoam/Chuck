# Share conversation behavior and isolate shell effects

**State:** R188–R193 are implemented and reviewed. R193 desktop selection closed
in `ada9525b`. Signed-in provider and physical phone
[acceptance](../features/ACCEPTANCE-GATES.md) remain open.
**Why:** The operator wants desktop and phone to share conversation rules while preserving their different interaction and history behavior.
**Relevant requirements:** [TS-08.R188–R193](../specs/tech/TS-08-frontend-presentation.md#220-conversation-ownership-across-desktop-and-phone),
TS-03.R74/R97/R99, TS-13.R18/R28–R29/R34, FS-03.R2–R5/R12/R36/R48–R50/R81–R86/R100/R118/R124–R129/R132–R137,
FS-20.R13/R49/R52/R62–R63, FS-01.R42–R43, FS-14.R18/R80, FS-21.R40,
[INV](../features/INVARIANTS.md) §1/§2/§3/§8/§11/§13/§14/§16/§17/§19/§20/§23.

## Outcome

Change an attachment or delivery rule once across desktop, dashboard and phone.
Keep phone paging changes independent of desktop reconciliation and draft storage.
Preserve existing behavior, wire formats, data lifetimes and access. Keep the
implemented five-message queue. Keep failed-refresh recovery and Think Tank UI changes
separate. Recheck their landed contracts before each overlapping slice.

## Included work and evidence by slice

1. **R188.** Author reviewed reply examples here first. The submission service work
   checks Go responses against them before migration (TS-01.R83). Run the real UI client and useInputDelivery
   tests for both shells. Assert display, conditional draft cleanup and recovery separately.
   Cover text and media, replay and ID conflict, held, queued, sent with claimed/writing/
   submitted, released, refusal, 409 delivery_uncertain, 202 quota_pending with unknown,
   Steer into current or new turn, Send now, promotion and stale hold. Verify no second
   send. Test an unresolved tracked Send across reload and a late withdrawal acknowledgement.
   The 43 examples are in `internal/server/testdata/submission_replies.json`. The expected
   UI results are in `submissionReplies.test.tsx`.
2. **R189.** Characterize Composer and AgentScreen, then migrate one shell at a time.
   Exercise two drops before render, partial capacity, folder rejection, remove, restore
   failure and agent replacement. During send test a newer same-page attachment selection
   and a second tab's text edit separately. Attachment caches are page-local. Characterize
   late cleanup against a second tab's saved files before migration and report any baseline
   loss separately under FS-03.R86. Do not add synchronization in this refactor. Check
   [FS-03.A62–A65/A102–A103](../specs/features/FS-03-chat.md#5-acceptance-criteria)
   and [FS-20.A20](../specs/features/FS-20-mobile-remote-control.md#5-acceptance-criteria).
3. **R190.** Compare live, replay and buffered snapshot results for repeated text with
   different IDs, late tool results, pending writes and both echo orders. Add an import
   guard for pure projection and shared question boundaries. Exercise FS-03.A98–A100
   and FS-20.A35 with remount, a second device, clock expiry and a late reply.
4. **R191 after R190.** First compare deterministic history traces against AgentScreen.
   Require parity for split messages, revision change mid-read, reconnect, late completion,
   failed prefetch, overlapping paging and gap fallback before moving scheduling. Then
   isolate viewport and screen parts incrementally. Keep characterization if the trial
   fails. Verify FS-20.A23–A24 in a browser including scroll position and focus.
5. **R192.** Move one event family at a time. Assert desktop task then run invalidation,
   room removal and draft cleanup without participant loss, reconnect of an unrelated
   query, and phone stale-stream rejection, foreground recovery and revocation.
6. **R193 after TS-04.R144–R145.** Compare launch, resume, switch and
   source restoration with server evidence. Share only proven equivalent form changes.
   Check defaults, overrides, catalog withdrawal and exact submitted assignments.

## State and ownership

| State and event | Next state and authoritative owner | Observable result |
|---|---|---|
| Draft loading or preparing, then switch agent | Browser retains original agent's draft, old preparation ends | No results or errors leak into another agent |
| Edit during restore or folder preparation | Current browser selection wins over stale restore | Typing or removal during preparation still admits the completed ZIP if it fits |
| Send in flight, then refusal or lost reply | Browser retains retry identity where applicable, server receipt decides consumption | Show refusal or uncertainty separately, no automatic resend |
| Accepted while draft changes | Receipt owns input, browser conditionally removes only submitted work | Newer edits survive, failed cleanup warns |
| Chat queue, then Cancel, Stop or restart | Server retains order on Cancel and releases remaining entries on Stop or restart | Recover individually, leave assignment queue rules intact |
| Plain-text withdrawal, then save or lease failure | Browser saves token slot before acknowledgement and applies once on success. Server recovers unacknowledged text on release, expiry or restart | Retry a saved slot by exact token, never merge an expired handoff |
| Tracked Send unresolved on reload | Browser snapshot reserves ranges until exact server decision | Confirm before reuse, retry same ID and payload only deliberately, clean up locally after acceptance |
| Unknown with quota automation, then automation ends | Server receipt remains authoritative | Suppress recovery during automation, refresh on settlement or loss of automation |
| Pending question, then 422 or transport error | Server owns deadline, card retains in-memory edits | Show field or request error without resolving locally |
| Answer, Skip, timeout, withdrawal, Cancel, Stop, restart or competing answer | Server settles once, card discards unsaved values | Show recorded outcome, refresh on 409, never reuse values for another question |
| Older read, then edit or owner replacement | Server history wins, phone invalidates obsolete read and pages | Late completion cannot release a newer read or alter its viewport |
| Reconnect on same history | Shell refreshes from server, browser retains local work | Preserve place and drafts subject to R191 gap fallback, replay no action |

## How we will know it works

For affected MSW suites block and record unexpected requests per test, assert the record
is empty after cleanup and reset handlers. Prove a missing handler and an extra request
whose failure is caught both fail the test. Limit this work to touched suites.
Run [completion checks](../features/CHECKS.md) and rendered desktop and phone checks.
Retain [manual gates](../features/ACCEPTANCE-GATES.md) for physical phone IME, paired
device and native folder behavior. Record evidence separately from simulated tests.
