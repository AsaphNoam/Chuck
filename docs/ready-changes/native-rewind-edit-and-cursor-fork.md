# Native rewind Edit and cursor Fork from here

**State:** In progress — slices 1–3 implemented 2026-12-09, reviewed, and NATIVE-REWIND-1 to -4
fixed 2026-12-10; slice 4 waits on packaged credentialed receipts (ACCEPTANCE-GATES.md).
**Why:** Operator `/design-feature` request on 2026-12-09. The operator approved the AIR
`_session/rewind` method for Edit and standard cursor forks for Fork from here, with no fork
fallback for Edit. They accepted the Codex persistent-fork cache miss and asked for cache
shares in receipts.
**Relevant requirements:** FS-01.R63–R64/A45–A46 (qualifying R60/R61); TS-04.R126–R129
(qualifying R110/R113/R122); TS-02.R72 (extending R69); TS-01.R51; INV §2/§5/§9/§11/§12/§15/
§19/§20/§23/§24.

## Outcome

Editing the last message keeps the same provider conversation and its prompt cache instead of
replacing it with a fork. Fork from here works on any runtime reporting fork and conversation
points, not only verified adapter versions. Clone is unchanged. Measurements show a persistent
Claude fork already reuses the cache. A Codex fork misses once by provider design, so receipts
record cache shares instead of adding a workaround.

## Included work

- Offer and normalize `session.cursors` and AIR `sessionRewind`. Record one cursor per root
  turn (TS-04.R126, TS-02.R72).
- Replace later-turn Edit's fork candidate with the durable rewind transition and read-back
  recovery (TS-04.R127). Keep first-turn Edit's fresh-context path.
- Send Fork from here as a cursor fork with the existing replay proof. Keep R110's fork point
  only for turns recorded before cursors (TS-04.R128).
- After FS-01.A45 receipts pass, remove the later-turn fork-candidate code, the
  `completeTurnForkVersion` advertisement and both complete-turn fork patches.
- Excluded: Clone changes, cache-key overrides, header rewriting, patched provider binaries,
  backfilling cursors from replay, phone or terminal Edit, and adapter version bumps.

## Suggested slices

1. Cursor capability, recording, storage and fake-ACP cursor/rewind support.
2. Rewind Edit transition, outcome mapping, read-back recovery and fault injection.
3. Cursor Fork from here with its unavailable reasons.
4. Packaged Claude/Codex receipts with cache shares, then retire the fork-candidate path and
   complete-turn patches.

## How we will know it works

FS-01.A43 still holds, together with A45 and A46. Run the normal Go, UI, spec and build checks,
focused race checks for the edit reservation, and the retained assembly contracts. Packaged
receipts prove the provider remembers earlier context, sees the revised message and not the
replaced reply, and record each cached-input share. Missing credentialed receipts stay owed in
ACCEPTANCE-GATES.md.

## State and ownership

Only Edit's durable transition changes. Cursor records follow their turns and conversation.
Cells give next state / owner / observable result.

| State | Restart | Stop or cancel | Owner replaced | Input refused or failed | Quota or timeout hold | Late callback from previous owner |
|---|---|---|---|---|---|---|
| preparing (reserved, before rewind is sent) | aborted / edit record / Edit again | Stop or Cancel: aborted / edit record / prior state and Edit again | aborted / edit record / Edit again | refused precondition: aborted / edit record / reason | not reachable; resume deadline failure aborts with Edit again | ignored by generation |
| rewinding (rewind sent, answer pending or lost) | running agents read back at startup, stopped ones on next resume: aborted, committed, or still rewinding when unresolved / edit record / Edit again, revised turn, or unresolved-history reason with Resume, Archive and Delete | Stop: runtime stops, record stays rewinding / edit record / read-back on next resume. Cancel cannot withdraw it. | read-back by new generation / edit record / editing in progress; Clone, Fork, Edit, switch and input blocked | refusal or definite error: aborted / edit record / mapped reason; ambiguous error or failed load: rewinding / edit record / read-back or Resume retry | timeout: read-back / edit record / editing in progress; no quota (no inference) | a reply or replay from an old generation decides nothing |
| committing / committed (after `rewound:true` or applied read-back) | TS-02.R69 completion and its single recovery submission | TS-01.R51 post-decision rules | TS-01.R51 | receipt owns delivery outcome | ordinary quota hold for the revised turn | ignored by generation |
