# Support Antigravity chat controls and coordinated work

**State:** Waiting to start

**Why:** Complete the operator-requested Antigravity expansion.

**Relevant requirements:** [FS-09.R96/A64](../specs/features/FS-09-backends.md#expanded-antigravity-support),
[TS-04.R134](../specs/tech/TS-04-integration-protocols.md#antigravity-integration-by-operation),
FS-03.R50/R57–R61/R88/R124–R130, FS-06, FS-09.A56, FS-14, FS-16, FS-18, FS-21, TS-04.R117–R118. INV §§1, 6, 11, 17, 19.

## Outcome

Expose supported Steer, questions, attachments, command and skill picks, context usage, thinking,
notices, tool diffs, structured file reports, native child activity and targeted background Stop on
their existing surfaces. Queued input and ordinary approvals remain usable on older builds. Tasks,
stages and Think Tanks can use skills, mail, wake, approvals and scoped results through the
configured chat backend.

## Included work

First close the supervised packaged path. Then qualify optional controls and event projections by
capability family, including the ordinary-approval and no-advertisement cases. Keep the published
agent operating instructions aligned with verified skill invocation.

Implementation touches internal/runtime/{capabilities,chat,permission,question}.go,
internal/server/files_commands.go, the command/skill and activity projections and the existing
task/pipeline/room integration fixtures.

## Dependencies

Reuses installed chat and the scoped coordination service. Verification can proceed while other
units add quota, source binding or terminal support.

## How we will know it works

Close FS-09.A56 on a packaged Mac. Trace one skill-based task through mail, wake, ordinary approval,
result, dependent stage and a room participant/judge exchange; include an unrelated approval. With
recorded frames and a qualified provider exercise Steer during tool execution and lost reply,
question answer/cancel, attachment rejection, child replay/permissions, targeted Stop,
context/compaction and file reporting. Inspect desktop and phone waiting states and absence of
unsupported controls.
