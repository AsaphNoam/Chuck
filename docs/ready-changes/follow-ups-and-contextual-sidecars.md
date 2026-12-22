# Follow-ups and contextual sidecars

**State:** Runtime, backend, desktop, retrieval and Codex native route implemented and reviewed.
Desktop, retrieval, provenance and Project Follow-ups repairs passed independent fix checks;
later architecture repairs also landed. See [HANDOFF.md](../features/HANDOFF.md) and its
settled-state archive for evidence, and [ACCEPTANCE-GATES.md](../features/ACCEPTANCE-GATES.md)
for remaining provider/device acceptance.

**Why:** Operator-requested follow-ups for questions and ideas encountered during a chat.
The agreed capture menu and revisit destinations follow the annotation interaction.

**Requirements:** [FS-23.R1–R7 and A1–A4](../specs/features/FS-23-follow-ups.md),
[FS-24.R1–R3 and A1–A2](../specs/features/FS-24-contextual-sidecars.md),
[TS-15.R1–R10](../specs/tech/TS-15-contextual-sidecars.md) and
[TS-16.R1–R12](../specs/tech/TS-16-follow-ups.md).
Relevant invariants include INV §2/§4–§6/§8–§10/§12–§16/§18–§20/§23–§24.

## Outcome

Capture an exact passage or rough thought immediately. Return to the same open item in the
agent tab or project modal, review it collaboratively, then revisit with the source, another
agent or a new agent. Generation uses the latest available context of the originating
conversation and returns a title and description once. People and agents control later edits.

## Implementation and acceptance

1. Establish the common bounded sidecar operation and its restricted reads. Exercise the
   actual packaged Claude and Codex interfaces first. Record which native mechanism can
   privately receive the operation, restrict effects and return its result. Exercise the
   same-model excerpt fallback wherever native admission fails.
2. Implement retained follow-ups and their scoped operator/agent access. Test the transaction
   and worker boundaries below with lost responses, restarts, conflicting writers and project
   removal/recreation. Exercise CLI access and direct agent creation with providers offline.
3. Connect desktop capture, navigation, counts, history and annotation-style revisit. Exercise
   all three destinations, including a cancelled launch and delivery failure after launch.
   Check a retained item is discoverable from an archived origin. Render the raised tab with
   zero files, a crowded reader and all supported desktop skins. Check focus and keyboard capture.
4. Record separate credentialed warm-context results for Claude and Codex. Capture effective
   model, route, available first-turn cache usage, a decision after the pin, a detail recovered
   after compaction, and absence of parent wake, transcript change or orphaned child. Record an
   unverified/unsupported native route explicitly. Fixture results do not settle provider gates.

## State and ownership

| Event | Durable owner and next state | Observable result |
|---|---|---|
| Human capture accepted, repeated, or refused | One transaction creates the open item, original inputs, pending formulation and receipt. Same request returns its item. Refusal commits nothing. | Open count includes the saved raw capture before generation. Rejected input remains available. |
| Agent creates a finished item | Store the supplied prose and evidence directly. | Ready on creation, with zero provider work. |
| Pending capture dispatched, capacity unavailable, parent busy or stopped | One worker claims an attempt. Bound waiting, select the usable origin revision/model, or use retained excerpts. Refuse an unverifiable origin. | Parent continues or stays stopped. Item remains usable while waiting or after a visible failure. |
| Provider success, quota, refused input, timeout or cancellation | Revoke execution/read authority and dispose owned resources. Commit validated prose only against the current open item, revision and attempt. Record recoverable failure otherwise. | One result or an actionable retry/manual edit on the existing capture. |
| Operator or agent edits, adds a source, resolves or reopens during generation | Item revision advances and settles the old attempt as superseded. Revoke its reads, dispose its child and keep submitted snapshots. | Generating indicator clears. Current edit and explicit status win even after a delayed callback. Counts reflect status alone. |
| Parent replaced, rewound or stopped during execution | A detached child may finish against its verified frozen context. Loss of the owning runtime invalidates a dependent run; terminate it and expose retry. | No parent restart, result injection or quiet switch to a different conversation. |
| Chuck restarts before claim or while running | Redispatch pending captures. Fence claimed attempts as interrupted and reconcile owned cleanup. Retry claims a new attempt for the same item. | No automatic replay of an uncertain provider call. Late results have no publication authority. |
| Revisit cancelled, sent, or interrupted | Draft stays with operator until submission. Durable command receipt binds accepted payload and destination, including reserved New agent ID before launch. Reconcile uncertain effects before retry. | Cancel keeps selection. Retry targets the same agent. Only explicit send delivers, and item status is preserved. |
| Agent/project archived or configuration removed | Retained collection and source evidence survive. A new project definition cannot acquire an old collection by slug. | Authorized history remains accessible. Missing source matches show the saved excerpt. |

Independent lifecycle design review completed on 2026-12-10. The review covered retained
project identity, launch and delivery uncertainty, provider fallback and restart ownership.
The design now explicitly settles superseded generation, revokes its reads and disposes the
child. No design blockers remain. Provider runs and desktop journeys are implementation gates.
