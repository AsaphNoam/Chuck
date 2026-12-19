# Clone, fork and edit Antigravity conversations

**State:** Waiting to start

**Why:** Complete the operator-requested Antigravity expansion.

**Relevant requirements:** [FS-09.R94/A62](../specs/features/FS-09-backends.md#expanded-antigravity-support),
[TS-04.R132](../specs/tech/TS-04-integration-protocols.md#antigravity-integration-by-operation),
FS-01.R36/R61/R63/R64, TS-04.R126–R129. INV §§1, 4, 5, 15, 19.

## Outcome

Clone creates an independent conversation at the latest completed turn. Fork from here creates one
at the proven selected turn. Edit of the first sent message restores its original starting context.
Editing a later eligible message rewinds that same native conversation and regenerates once. Files
already changed remain as they are. Availability and recovery reasons distinguish the four
operations.

## Included work

Qualify head fork and first-message Edit before the chosen-turn fixture. Exercise model readback and
scoped registration on the child. Run the rewind/uncertain-acknowledgement cases as a distinct
slice.

Implementation touches internal/server/{clone,edit}.go, internal/state/edits.go,
internal/runtime/{fork,cursor,chat}.go and the existing message actions.

## Dependencies

Coordinate with the existing native-rewind work. Plain fork can ship independently of per-message
proof or in-place rewind.

## How we will know it works

Against a fork-capable build run idle and stopped Clone, first-message Edit with attachments, and a
three-turn fork with similar replies and trailing tool output. Check retained and excluded context
independently of visible text. On a rewind-capable build interrupt a later Edit after the request,
reconcile by load, and verify one revised turn, same native ID and unchanged files. Cover old
history, unsupported builds, busy and owned turns.
