# Supervise Antigravity terminal sessions and hooks

**State:** Waiting to start

**Why:** Complete the operator-requested Antigravity expansion.

**Relevant requirements:** [FS-09.R97/A65](../specs/features/FS-09-backends.md#expanded-antigravity-support),
[TS-04.R135](../specs/tech/TS-04-integration-protocols.md#antigravity-integration-by-operation),
FS-01.R15, FS-07.R1–R3, FS-09.R26, TS-04. INV §§1, 4, 6, 9, 12, 16.

## Outcome

A qualified interactive Antigravity backend supports terminal launch, Stop, Resume and switching on
supported drivers, including archive visibility, native session identity and hook-derived status. An
unsupported combination returns terminal_unavailable with a reason before changing agent ownership.

## Included work

Capture real interactive startup, hook and native session evidence. Integrate only the drivers that
meet the existing terminal contract and verify the lifecycle checklist through their normal entry
points.

Implementation touches internal/backend/adapter.go, internal/runtime/terminal,
internal/server/{terminal,launch,switch}.go and the shared hook receiver.

## Dependencies

Depends on a launch-scoped native hook/registration mechanism and additive launch inputs. A CLI that
can render a TUI alone cannot satisfy the terminal contract.

## How we will know it works

For each advertised driver exercise detached output with zero/two viewers, mailbox delivery or
explicit recipient exclusion, hook status, approval wait, turn-budget reset, Stop, Resume, switch
both ways and abrupt exit. Verify a single archive identity, clean registrations/processes and
failure rollback. Check capabilities/API/New Agent agree for an unsupported version or driver.
