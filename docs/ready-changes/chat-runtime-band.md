# Restyle the chat runtime controls

**State:** Paused
**Why:** Operator request, 2026-12-24; withdrawn from v0.31.0 the same day.
**Relevant requirements:** FS-03.R140/A108 (deferred), FS-03.R47/R88, TS-08.R55, INV §§8/13/17

## Outcome
Backend, Model, Effort and Permissions share one compact control style, and Permissions rests as
the current mode until opened.

## Included work
Start from `40056a41`, which Git retains. The desktop chat header only; apply rules are unchanged.

## How we will know it works
FS-03.A108, plus three conditions from the review of `40056a41`:

- Keyboard focus survives a pending permission change, and Escape then folds the choices.
- Effort keeps its live state separate from the staged backend and model (FS-03.A30).
- A menu fits the available height: at 1024×500 with 32 models, the last option is visible
  and selectable after End.

## Waiting on
The operator's choice of look: outlined buttons as built, Quiet (no outline until hover or open),
or One bar (joined outline). Compare them in `runtime-mockup.html` in shared resources
`chat-runtime-band/`.
