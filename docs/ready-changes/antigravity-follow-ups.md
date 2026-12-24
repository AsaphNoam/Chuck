# Generate follow-ups in isolated Antigravity sessions

**State:** Fixture implementation complete on main. The
[product review findings](../archive/state/HANDOFF-through-2026-12-25.md#generate-follow-ups-in-isolated-antigravity-sessions)
AGY-FOLLOWUP-1 through -4 closed in `11dc09dd`. Design verification in `a3c15798`
closed AGY-FOLLOWUP-DESIGN-1 through -3.
The separate fresh and native FS-09.A63 activation gates remain open.

**Why:** Complete the operator-requested Antigravity expansion.

**Relevant requirements:** [FS-09.R95/A63](../specs/features/FS-09-backends.md#expanded-antigravity-support),
[TS-04.R133](../specs/tech/TS-04-integration-protocols.md#antigravity-integration-by-operation),
FS-23, FS-24.R1–R3, TS-15.R1–R10, TS-16.R7–R8.
INV §§1, 4–6, 12, 14–18, 20, 23–24.

## Outcome

Follow-up formulation uses an isolated native branch when qualified, or a temporary fresh context on
the originating provider and model with frozen excerpts. Busy parents may keep working. Capture and
manual editing stay available when generation fails. Generated results belong only to the current
requesting item and attempt.

## Included work

Implement the independent selectors and runtime guards, executable propagation and model
readback, native boundary proof, and per-allocation settlement in the existing sidecar and
Follow-ups path. Reuse the Follow-ups worker, private sink, retrieval grants and manual editing.
Fixtures can supply route proofs to exercise the path. Production must refuse both routes
until independently qualified for the exact selection and profile.

Use `internal/runtime/sidecar.go` and the shared isolated-launch seam in
`internal/runtime/quota_check.go`, along with `internal/server/follow_ups.go`,
`internal/server/sidecar_retrieval.go` and `internal/state/sidecar_cleanups.go`.
The sidecar participates in teardown and restart reconciliation as attempt-owned execution.
Its isolated launch carries the exact selection and restricted setup. It has no agent session
row, resumable chat, mailbox, PTY fan-out, ordinary hook/status registration or parent turn-budget
reset. Consume its turn boundary in the private sink and expose only qualified capability.

## Dependencies

Shares attempt ownership with the existing contextual-sidecar unit. R132 supplies boundary
vocabulary. A persistent Clone receipt supplies no isolation or disposal authority.

## Lifecycle

| Event | Next state and durable owner | Observable result |
|---|---|---|
| Pending item claimed, but invalid input, stale origin or neither eligible route | Follow-ups worker settles the exact attempt without allocating | Existing item remains editable with a generation failure |
| Worker or reconciliation adapter starts | The ledger owns scratch before creation and the process birth before the adapter can initialize | Restart can release local-only startup without a provider call |
| Eligible route about to allocate | Worker persists the route allocation in the cleanup ledger before releasing the effect | Allocation is covered even before an ID arrives |
| Allocation acknowledged with proved ownership | Worker records the ID against that allocation and verifies restricted setup, effective model and native cut where applicable | Only verified setup can send a formulation prompt |
| Definite refusal, unproved native cut, or busy/advanced parent on unchanged revision/session/selection | Worker settles any native allocation first, then independently admits and reserves fresh over the frozen prefix if eligible | Fresh has its own route result. With no qualified fresh route, generation fails |
| Lost reply, source-ID echo, unknown ownership, or failed disposal without settlement proof | Allocation remains owed. The worker runs bounded cleanup and hands off residual work to the reconciler | Cleanup remains visible. No fallback or item generation retry while owed |
| Formulation prompt may have been emitted and has no confirmed terminal outcome | Worker settles cleanup and records attempt failure | Capture survives without an automatic fresh prompt |
| Cancel, timeout, manual edit, resolve, delete or supersede | Follow-ups revokes delivery authority and the grant. Worker or reconciler still owns cleanup for that allocation | Item state and manual edits survive. Cancellation never stops the parent |
| Restart before allocation reply, before ID recording, or during either route | Claimed attempt becomes interrupted. Reconciler claims only owed allocations under their creating scope | No replay. If native had already settled, reconcile only any independently recorded fresh obligation |
| Crash after provider disposal and before ledger settlement | Reconciler verifies release idempotently by the original allocation identity | No parent deletion and no duplicate allocation |
| Scope unavailable during reconciliation | Reconciler retains the allocation with bounded retry and visible blocker until exact-scope proof is available | Manual editing remains available and generation retry stays blocked |
| Valid result and durably settled cleanup | Existing item/attempt/revision transaction checks current authority under the attempt deadline. Native publication holds the origin's idle turn lock across its final head check and commit | One generated result with actual route, eligible fresh continuation on head advancement, or a stale/cancelled outcome |
| Late allocation or prompt callback | Only the matching still-owed allocation may use verified allocation evidence. A fenced prompt callback changes no item or route state | No cleanup of the replacement, republish, wake or registration |
| Explicit retry after settlement | Follow-ups claims a new attempt and freezes the current origin again | Same item, new attempt and fresh qualification checks |

## Fixture acceptance

Use fake ACP, persisted state and the Follow-ups HTTP entry points. Assert on frames, exact
executable/profile/selection, ledger transitions and resulting item state.

- Run fresh-only, native-only, both and neither. Check busy and refused native with no fresh
  receipt, route withdrawal between selection and effect, executable replacement at the same
  path, account rebind, and missing or mismatched model readback. Assert zero formulation frames
  without matching evidence and zero allocation frames for refused allocation admission.
- Require the complete native boundary independently of prose. Withhold a later correction or
  trailing tool result, return a wrong cut with identical adjacent reply text, diverge the
  provider head of a stopped parent and append to the parent during native work. Verify that
  only a qualified fresh route over the original frozen prefix can recover where allowed.
  Exercise Edit, rewind and selection replacement as stale failures.
- Inject lost replies, restart before ID recording, source-ID echo, scope mismatch, disposal
  failure, and crashes both before native settlement and during fresh fallback after settlement.
  Verify correlation, idempotence, retry fencing and exact teardown. Include cancellation,
  timeout, invalid input, manual editing and superseded late allocation and result callbacks.
- Verify grant attribution, bounded frozen reads, expiry and revocation, the excerpt-only
  profile, and rejection of writes, shell, dispatch, inherited tools and ordinary approval
  requests. Observe one guarded publication and unchanged parent transcript, queue, approvals,
  registration and working state. Test receipt-free production admission explicitly.

## Packaged signed-in activation

The provider qualification operator owns the two [FS-09.A63 gates](../features/ACCEPTANCE-GATES.md#antigravity-follow-up-activation).
Each needs its own packaged signed-in receipt for the exact R133 selection and profile, with
model readback, provider-side restrictions, latest-correction evidence and disposal even across
lost replies and restart. Native additionally proves the complete source cut and independent
lifetime. Verify provider history and absence of stray sessions. Record cache usage only when
reported by the provider. Fixture success leaves both production routes unavailable.
