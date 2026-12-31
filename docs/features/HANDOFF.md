# Chuck — Implementation handoff

## Current position

v0.35.0 is published at `fc2478e3` with annotated tag `fdfa28f9`.
[Release and installation evidence](../archive/state/RELEASE-v0.35.0-notes.md).
All five implementation reviews and repairs are closed. Both full Go variants,
2,114 UI tests, specs, combined embed/dist and hosted Release CI passed.
All seven public assets matched published digests; archive/manifest verification
and isolated Mac upgrade, rollback and update-forward passed. Main CI also passed all verification.
The database migrated from schema 116 to 119. Rollback restores only the binary,
preserving schema 119; the v0.34.0 dashboard cannot open that home. Update forward
to a compatible release. The older dashboard was not run against the migrated home.

The original dirty checkout and its separate new commits were preserved.
[Prior handoff and detailed repair evidence](../archive/state/HANDOFF-through-2026-12-31.md).

## Active change

No additional release task is authorized. Publication used isolated release/v035-codex
from 31720611 with reviews and repairs through 37cf979c, plus Side Chat build guard
a10f9088 and verified release preparation. The user waived architecture review
for v0.35.0 only; its missing-receipt gate was waived, not passed. CI excludes
exactly v0.35.0/0.35.0 from that step, following v0.29.0.

## Review queue

Empty. All five release units and their repairs are closed. Native acceptance remains
separate. Other ongoing checkpoints and investigations retain their owners and evidence
in the archived handoff; no additional release task is authorized.

## Review findings

### SKILL-PICK-DUPLICATE-1 — Android phone skill picker investigation — **Fix model:** medium — Codex Sol 6.1/6.2 or Claude Opus 5.5.

- **Must fix** **SKILL-PICK-IME-1** — The Android Chrome recording reproduces text corruption
  and loss of the selected command on the final Space after `/work` → tap Work → type `after`.
  `AgentScreen.tsx` replaces the focused textarea's token and sets the caret without changing the
  offset in this case. The Android keyboard appears to retain the original word and then applies
  a correction over the selected command. See the probable mechanism and modeled input above.
  Validate a phone acceptance path that updates the keyboard's editing context while preserving
  focus, normal text correction, and the exact command invocation. The distinguishing acceptance
  case is this sequence on Android Chrome with the software keyboard open, including one normal
  text correction after the inserted separator (FS-20.R58/A29, TS-08.R177/R180, INV §§13/17).
  The Android acceptance path now focuses a fresh textarea with the committed value and caret.
  Chromium with a Pixel profile verifies node replacement, focus, caret, the retained blue name,
  and canonical saved draft. Independent fix review found no material defects. Physical Android
  keyboard verification remains owed in [ACCEPTANCE-GATES.md](ACCEPTANCE-GATES.md).
  The operator waived this check for v0.30.0 on 2026-12-22, for v0.31.0 on 2026-12-24 and for
  v0.32.0 on 2026-12-26. On 2026-12-30 the operator renewed it separately for v0.33.0 and v0.34.0.
  Each waiver covers that version only.

  **SKILL-PICK-PAINT-1 repaired.** The active-pick selector now overrides the phone's default
  textarea color. The rendered phone matrix verifies transparent native text under the blue layer
  at 360, 390 and 430px (TS-08.R180, INV §§13/17). The rendered suite went from 41/45 to 45/45.

## Blocked on human

The operator carries the v0.34 Android, Ubuntu desktop/SSH/signed-in provider and Side Chat
signed-in/physical-phone waivers forward for v0.35.0 only. These checks are unverified,
remain owed to their existing provider/device operators, and are not passes.
WSL2, other signed-in provider and native/device checks remain owed as listed in
[acceptance gates](ACCEPTANCE-GATES.md). No new waiver is inferred for those gates.

## Release record

v0.35.0 published with 27 commits atomically to main and its annotated tag.
Release CI and main CI passed. Owed native/provider/device gates retain their
existing owners in acceptance gates.
