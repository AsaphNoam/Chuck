# Complete the server package extraction

**State:** In progress. R86–R88 reviews are closed. R89 quota is ready for independent review. R90 assesses Follow-ups and submission separately.
**Why:** Give the existing services private Go package boundaries and independently runnable tests. The operator approved a technical extraction only.
**Relevant requirements:** [FS-00.A1](../specs/features/FS-00-product-overview.md#32-compatibility-across-service-changes),
[TS-01.R85–R91](../specs/tech/TS-01-architecture.md#complete-the-server-package-extraction),
TS-01.R49/R56–R66/R75–R84, TS-03.R74/R99, TS-08.R188, TS-10.R19/R28/R35/R48,
TS-12.R15–R16, TS-14.R6/R10/R23, TS-16.R1–R11 and [INV](../features/INVARIANTS.md) §§2, 4–6, 10–11, 15, 17–20, 23.

## Outcome

Ship four Go packages with their actual decision logic and tests. Preserve behavior,
storage, retention, recovery, authorization, protocols and performance requirements.
Keep existing reliability repairs. Report an unrelated defect separately. This change
owns the remaining package moves from [execution](agent-execution-and-lifecycle.md)
and [application services](application-services-and-server-composition.md). It neither
reopens nor satisfies their separate provider, driver or device acceptance gates.

## Included work

1. Characterize each boundary before moving it. Extend the guards in
   `agent_lifecycle_test.go`, `lifecycle_start_test.go` and
   `derived_effects_inventory_test.go` with each move. Retain integration tests in server.
2. **Execution, R86.** Encapsulate direct gate users before moving the owner to
   `internal/agentlife`. Exercise both checkout orders, archive cancellation, Edit to
   peer Stop, delayed exit, failed registration and Switch rollback (FS-01.A7–A12,
   FS-06.A31, FS-14.A59–A60, FS-19.A3–A4). Retain `TestCheckoutReservationsExcludeAliases`.
3. **Rooms, R87.** Capture and settlement can move independently. Move progression
   and teardown against guarded execution. Test uncommitted input, withheld openings,
   judge launch racing pipeline Stop and a private successor (FS-21.A13/A25/A27/A35).
4. **Tasks, R88.** Move the admission, progression and cleanup cycle with its controls.
   Verify REST and agent authorization, assignment, lost start settlement, capacity and
   waiter recovery (FS-16.R21–R25/R48/R60–R61).
5. **Quota, R89.** Use the settled room, task and execution boundaries. Exercise
   manual supersession, both lock orders, check cleanup, refused writes and restart
   (FS-01.A24–A27). Check the cleanup assertions from A34 locally. Signed-in evidence
   stays with the existing acceptance gate. Preserve bounded progress past blocked work.
6. **Follow-ups and submission, R90.** Assess each separately. Verify origin replacement,
   attempt recovery and lost Revisit responses (FS-23.A1–A4), and compare all reviewed
   TS-08.R188 examples through actual Go writers before and after submission moves.
   Extend `TestAntigravityFollowUpRechecksAtProviderWrite` to verify that replacement
   or retry winning before admission prevents a stale provider write, even if Follow-ups
   stays local. Check publication separately.
   Record any retained responsibility and its evidence. For a required package, stop
   the affected slice for an explicit scope decision if extraction proves incompatible.

## State and ownership

The package move changes code visibility only. These are existing transitions to verify.

| State and event | Next state and durable owner | Observable result |
|---|---|---|
| Start fails or a replaced process exits late | Existing launch or recovery records govern cleanup for that generation | No second execution or lost replacement access |
| Stop or cancellation races Edit, archive or checkout removal | Existing claims hand off or release under their current guards. Persistent decisions survive restart | No control of a later generation or deletion during use |
| Room completion, capture failure or late launch | Room transaction seals or retains a hold. Pipeline retains pending teardown | A private successor survives. No invented contribution or duplicate judge result |
| Task start or cleanup write refused, then retry or restart | Exact attempt or release intent governs recovery | No double spend, repeated launch or premature waiter activation |
| Quota wake invalidated or check times out | Episode and exact attempt govern discard, hold or cleanup | No manual cancellation of a replacement, prompt replay or premature notice |
| Follow-up origin changes or submission reply is lost | Existing revision or receipt controls publication and replay | No stale overwrite, duplicate delivery or lost recovery input |

## How we will know it works

Run the package tests separately and together with server integration checks. Verify
R91 with negative controls and race tests at affected handoffs. Exercise the repaired
settlement and progress cases from `fc340137` and `9b877853`. Follow the
[completion checks](../features/CHECKS.md). Record the R91 inventory in the
implementation handoff. No required package can close on private types inside server.
