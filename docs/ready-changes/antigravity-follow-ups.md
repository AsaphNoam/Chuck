# Generate follow-ups in isolated Antigravity sessions

**State:** Waiting to start

**Why:** Complete the operator-requested Antigravity expansion.

**Relevant requirements:** [FS-09.R95/A63](../specs/features/FS-09-backends.md#expanded-antigravity-support),
[TS-04.R133](../specs/tech/TS-04-integration-protocols.md#antigravity-integration-by-operation),
FS-23, FS-24.R1–R3, TS-15, TS-16. INV §§4, 5, 14, 15, 18.

## Outcome

Follow-up formulation uses an isolated native branch when qualified, or a temporary fresh context on
the originating provider and model with frozen excerpts. Busy parents may keep working. Capture and
manual editing stay available when generation fails. Generated results belong only to the current
requesting item and attempt.

## Included work

Prove the fresh tool restrictions and disposal first. Register native isolation only with separate
evidence; measure cache usage only if reported. Reuse the existing follow-up worker and manual
fallback.

Implementation touches internal/runtime/sidecar.go,
internal/server/{follow_ups,sidecar_retrieval}.go and internal/state/sidecar_cleanups.go.

## Dependencies

Shares attempt ownership with the existing contextual-sidecar unit. A successful persistent Clone is
useful evidence for branching only.

## How we will know it works

Run fresh and branched receipts independently. Pin a statement corrected later and verify the
generated result sees the correction. Exercise a busy/stopped parent, read-only retrieval, attempted
writes/dispatch, cancellation, restart and superseded late completion. Verify the parent transcript,
queue and provider history, absence of stray agents/children, and recovery after disposal failure.
