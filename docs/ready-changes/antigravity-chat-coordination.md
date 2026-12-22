# Support Antigravity chat controls and coordinated work

**State:** Fixture-backed implementation `6117342d..0b7426f5` reviewed in `c1faf2f1`.
AGY-CHAT-1/-2 repaired in `c1b92ea8` after an independent fix check and its residual repair.
Signed-in A56/A64 gates remain in
[ACCEPTANCE-GATES.md](../features/ACCEPTANCE-GATES.md#antigravity-chat-control-and-coordination-activation).

**Why:** Complete the operator-requested Antigravity expansion.

**Relevant requirements:** [FS-09.R96/A64](../specs/features/FS-09-backends.md#expanded-antigravity-support),
[TS-04.R134](../specs/tech/TS-04-integration-protocols.md#antigravity-integration-by-operation),
FS-03.R50/R57–R61/R88/R124–R130, FS-06.R24–R27, FS-09.A56, FS-14.R70–R71/R83–R84,
FS-16.R4/R17/R61, FS-18, FS-21.R42, TS-03.R44, TS-04.R51/R64/R117–R118, TS-10.R31/R65,
TS-13.R35.
INV §§1, 4–6, 11, 15, 17–19, 23.

## Outcome

Expose supported Steer, questions, attachments, command and skill picks, context usage, thinking,
notices, tool diffs, structured file reports, native child activity and targeted background Stop on
their existing surfaces. Queued input and ordinary approvals remain usable on older builds. Tasks,
stages and Think Tanks can use skills, mail, wake, approvals and scoped results through the
configured chat backend.

## Included work

After independent design verification, implement and exercise the isolated fixture matrix.
Use the existing packaged A56 gate before production activation. Record the A64 signed-in
coordination journey and each optional operation's qualification separately. Keep unsupported
controls disabled and the published operating instructions aligned with verified skill invocation.

Implementation touches internal/runtime/{capabilities,chat,permission,question}.go,
internal/server/files_commands.go, the command/skill and activity projections and the existing
task/pipeline/room integration fixtures. Carry the issuing generation through the existing
background Stop projection and HTTP route to the runtime admission check.
Carry the originating execution handle and turn from the admitted Antigravity assignment
through ordinary approval and the scoped MCP report into the shared result transaction.

## Dependencies

Reuses installed chat and the scoped coordination service. Verification can proceed while other
units add quota, source binding or terminal support.

## How we will know it works

Exercise the following transitions in the Antigravity fake-ACP integration with wire-call counts,
durable record and cleanup assertions, and desktop/phone feedback. Reuse the existing owners.

| Event or barrier | Next state and durable owner | Observable result |
| --- | --- | --- |
| Missing, unqualified or withdrawn Steer advertisement, including reconnect | Existing queue owns any held Send. No Steer receipt advances. | Zero Steer RPCs. Queued Send delivers. |
| Qualified Steer reaches idle, or its acknowledgement is lost | Existing consumption receipt owns the input. Proven idle non-consumption hands it to the reserved host turn. Uncertain consumption stays on the receipt. | Count one consumption in the proven path. No second dispatch for the uncertain input. |
| Stop arrives after Resume with a reused raw ID, or names a missing, terminal or non-stoppable target | Current registration and activity keep their last state. | Zero Stop RPCs and a refusal. |
| Qualified Stop accepts, refuses or loses terminal evidence | The normalized activity history owns settlement. An accepted request waits for its correlated terminal event. Refusal or timeout keeps the last reported state. | One terminal update for the chosen target. A bounded error or retry on missing evidence. Old-generation frames cannot settle the replacement. |
| Mail wake is interrupted or the callback arrives after replacement | The existing durable mail activation claim settles or recovers under its own identity. | No duplicate wake or replay of ambiguously delivered input. |
| Task creator cancels, run operator stops, or runtime exits/restarts while the report awaits ordinary approval | Cancellation or interruption settles through the task/run/room owner. Pending permission and old registration are retired through shared teardown. No accepted result exists. | No dependent release or stage successor from the pending report. Room/run shows the existing stop or recovery state. |
| Approved delivery is held, then the task is cancelled, or the same borrowed runtime takes another assignment in the same generation | The incoming report still names its original attempt and turn. Shared acceptance refuses stale or missing bindings. The replacement assignment retains ownership. | No task result, registered work result, release intent or dependent wake attributable to the stale or unbound report. Repeat with a later turn under the same handle and with a mismatched turn from the replacement. |
| Current execution reports under ordinary approval | After the original invocation is approved, the shared transaction commits the exact execution's result and release intent. | One accepted settlement on repeat delivery. Denial or cancel at approval yields no result. The legacy handle-less standalone caller outside this route still succeeds. |
| Restart after report or judge result commits and before reply or release | Task/attempt/generation/turn result, accepted stage result with cleanup obligation, or current room turn with published judge result remains authoritative. Recovery reconciles owed release. | One committed result. Only the valid next dependent, stage or room transition occurs, after applicable cleanup. |
| Retry or old-owner callback after cancel, restart or replacement | The current durable owner fences the stale attempt or turn. Cleanup belongs to the exact recorded claim and generation. | No second settlement, wake or successor. Created/woken runtimes are released through shared teardown. Unrelated private turns on borrowed agents survive. |

Check validated frames, form answer/cancel, attachment bounds, replace-only command snapshots,
child replay/permissions, context/compaction and file reporting. Verify ordinary approval and
an unrelated approval, current scoped inventory at launch/wake, and existing peer Stop authority.
Use the review's defensive Stop cases and handle-less delayed report overlay as negative
controls. The fake-ACP report check crosses the permission gate and real scoped MCP caller
boundary. Assert persisted state and dependent effects independently of the tool reply.

Close FS-09.A56 on a packaged Mac with a personally signed-in, pinned executable. Record separate
FS-09.A64 receipts for real project skill invocation through mail, wake, ordinary approval,
result, dependent stage and room participant/judge exchange, including an unrelated approval,
and for each supported optional operation. Demonstrate that the selected executable and
ACP/MCP contract preserve the exact ordinary report arguments through approval and prevent
delivery on denial or cancellation. Record the executable and negotiated contract with each
native operation's evidence. Both signed-in gates are open.
