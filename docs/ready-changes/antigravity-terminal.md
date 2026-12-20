# Supervise Antigravity terminal sessions and hooks

**State:** Fixture-backed implementation `a3ef6fe6..80d80785`, review findings repaired in
`02a48ab3` and `3951f814` after an independent fix check. All native operations await their
separate [signed-in and external-driver receipts](../features/ACCEPTANCE-GATES.md#antigravity-terminal-activation).

**Why:** Complete the operator-requested Antigravity expansion.

**Relevant requirements:** [FS-09.R97/A65](../specs/features/FS-09-backends.md#expanded-antigravity-support),
[TS-04.R135](../specs/tech/TS-04-integration-protocols.md#antigravity-integration-by-operation),
FS-01.R14–R16/R20/R25–R28, FS-07.R1–R3/R14–R19/R25/A11–A12, FS-09.R26,
TS-04.R6–R8/R102/R117. INV §§1–6, 9, 12, 14–16, 20, 23–24.

## Outcome

A qualified Antigravity generation has an owned terminal view, archive and verified root conversation.
The operator can detach and return, answer ordinary approvals in the terminal, Stop and recover
history, and switch interfaces where the exact direction is qualified. An unavailable selection
shows its reason before source ownership changes. A cutover failure restores the exact source or
exposes the failed stage and remaining cleanup through normal recovery.

## Included work

First implement the shared preflight, rollback and lifecycle repairs with fixtures. Exercise the
per-item/per-operation eligibility projection with synthetic receipts and the generation-scoped
startup, hook and cleanup seams with disposable fixtures. Ship useful shared corrections, such as
restoring the recorded driver and closing an owned view on abrupt exit, independently of whether
an Antigravity candidate qualifies. Preserve shipped profiles and terminal/mailbox exclusions.

Use the existing backend resolver, terminal drivers, launch/Resume/Switch handlers, hook receiver,
registration cleanup and restart reconciler. Exercise archive state, launch composition, output
drain, recipient exclusion, real-turn mapping, reconciliation, scoped status, eligibility and
teardown per INV §6. Keep Antigravity controls closed until the matching live receipts exist.

## Dependencies

Native activation depends on launch-scoped hook delivery, effective additive inputs, root identity
and turn evidence from the selected provider. The archived review evidence in shared project
resources under `antigravity-terminal-design-review/` records isolated 1.5.20 help/version output,
the documented hook locations and payload, and the defensive fixture and defect probes. Those
artifacts leave launch-only hooks, additive persona, approval-wait and root prompt correlation
unproved. If the candidate lacks a required carrier, record that blocker and leave the dependent
operations unavailable. Preserve live profiles, ordinary approval policy and provider-managed auth.

## Lifecycle transitions

| Current state and event | Next state and owner | Observable result |
| --- | --- | --- |
| Launch/Resume request or live Switch source, preflight refused | Existing lifecycle owner retains its state | Reason returned, zero source Cancel/Stop or target effects |
| Valid plan, winning lifecycle claim | Pending start, or source teardown followed by pending target start under the same claim | Requests for a competing start refuse. Source cutover waits for proved teardown |
| Pending start, early authenticated root callback | Startup owner retains one bounded candidate until driver and input proof arrive | No published running state or native ID until all proof joins |
| Pending start, proof joins and persists | Current generation and archive own the verified root ID | Launch/Resume succeeds, or Switch reports `native_resume` on the same agent |
| Pending start, cancellation/Stop, failed write, mismatched/missing evidence or deadline | Same generation retires through shared cleanup | No success. Return the stage and reason. For Switch, restore the frozen source only after target cleanup is proved |
| Live root prompt, approval or turn end | Current generation's correlated turn owner | One reset per prompt, `waiting_input` from real approval evidence, then current-turn or idle status. Provider quota refusal uses the qualified turn outcome. No automatic continuation is added |
| Live viewer detaches | Same process and view owner | Viewing can resume per driver, with no lifecycle settlement |
| Stop, source cutover, crash or shutdown | Retiring generation owns group, view, registration and partial writes | Retire admission immediately. Confirm exact group and view cleanup before clearing ownership or reporting done |
| Process/group or view proof is inconclusive, including after restart | Durable recovery ownership stays with that generation | Reason and Stop/reconciliation remain available. No competing process or unsafe signal |
| Restart with partial startup or cutover | Reconciler fences old credentials and settles the recorded generations and archive checkpoint | Recover interrupted history. No implicit target success or unproved automatic restore |
| Target cleaned, exact source restored or restore fails | Fresh source generation after confirmation, or original archive with failed recovery reason | Rolled-back response only for confirmed restore. Failed restore retains history and any unresolved cleanup ownership |
| Duplicate/late hook, turn or exit callback | Current generation or retirement owner only | Idempotent current evidence, stale or foreign evidence has no effect |

## How we will know it works

**Fixture-backed acceptance.** Run FS-09.A65 through normal entry points with fake provider events,
isolated processes and driver fixtures. Include runtime input readback refusal, a stale receipt
between display and admission, substitution before spawn, simultaneous launches and a retired
registration, callbacks on either side of process proof, nested and duplicate events, and an
approval wait across multiple invocations. Assert one reset per accepted prompt. Turn both review
probes into passing regressions. Inject faults after registration, driver proof, archive writes and
running-state persistence, including a leaderless surviving group, unknown birth proof and failure
to close the owned view. Restart and retry while cleanup is pending. Check that delayed old
callbacks leave both the replacement and a second agent intact. Exercise each refusal and partial
write on fresh Launch, Resume or Switch as applicable, with archive and native ID assertions.

**Packaged signed-in qualification.** Record an independent result for every offered exact
provider/driver/operation tuple. Record executable source, path, fingerprint, version, platform,
model, applicable launch/auth semantics, driver identity and native/ACP contract without secrets.
Verify Launch with safe Stop and abrupt-exit cleanup, then Resume and each native Switch direction
as distinct gates. Qualify exact source restoration for each offered Switch. Verify effective launch
inputs, hook and any approved scoped coordination admission on two concurrent launches, then
retirement refusal. Capture real approval and turn evidence and native conversation continuity.
xterm uses Chuck's PTY hub with zero/two viewers. tmux uses an existing server and native reattach.
iTerm2 uses its actual native view. Verify detach, bounded output and exact cleanup/restart on each
surface, including FS-07.A12 for external drivers. Each missing or failed receipt keeps the matching
operation and its dependents unavailable. The provider qualification operator owns these gates.
