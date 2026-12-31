# Chuck — Implementation handoff

## Current position

v0.35.0 preparation is on isolated `release/v035-codex`, based on `31720611`
with all five reviews and repairs through `37cf979c`. The original dirty checkout,
its separate commits, website.zip and dist/ are excluded and preserved.
[Prior handoff and detailed repair evidence](../archive/state/HANDOFF-through-2026-12-31.md).
[Release evidence](../archive/state/RELEASE-v0.35.0-notes.md).

## Active change

Release owner: combined embed, full suites, dist, main and annotated tag publication,
hosted verification and scoped closeout for v0.35.0 only. User authorized main and tag
push after the five units close, with no force push. Architecture review is explicitly
waived for this version; release CI skips its receipt step for exactly v0.35.0/0.35.0.
Do not represent that waiver as a passing architectural gate.

PROJECT-NEW-AGENT closed cleanly in `12269600`. AGENT-CARDS closed in `15edcd9f`;
FILES-EXPLORER repairs `4d07ccb6`/`5772cb8e` passed independent residual verification;
SIDE-CHAT-REDESIGN closed in `cbe48c8f`; GROUP-ORDER closed in `37cf979c` after
`ceb7ef3e`. Detailed independent rendered and regression evidence is archived above.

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

Both full Go variants, all 2,114 UI tests, final specs, diff checks, focused knowledge
checks and make dist VERSION=0.35.0 passed. Candidate d0a5303a rebuilt with clean embed.
The missing architecture receipt gate is waived, not passed. Publication pending;
see release evidence above. Logs are retained in shared resources `release-v0.35.0/`.
