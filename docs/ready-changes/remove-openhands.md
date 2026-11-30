# Remove OpenHands from Chuck

**State:** Waiting to start

**Requirements:** [FS-09.R86/A55](../specs/features/FS-09-backends.md),
[TS-01.R53](../specs/tech/TS-01-architecture.md), INV §§10–11.

The sole operator has never used OpenHands. Remove the provider end to end in one change.
The shell-selected Chuck catalog contained no entry of that type when checked on 2026-12-01.

- Remove the provider-specific adapter, probe, seed, launch handling, onboarding fields,
  Settings choices, and UI/API type declarations. Preserve shared ACP behavior and Antigravity's
  opt-in starter. Replace shared test fixtures that happen to use OpenHands with a surviving
  provider that exercises the same behavior.
- Reconcile current provider lists in feature and technical specs, operator and agent
  instructions, pending work, and live acceptance gates. Keep OpenCode coverage where a gate
  previously named both. Historical release and review records retain their original scope.
- Verify A55 at the API and UI boundaries, run surviving adapter and OpenCode launch coverage,
  regenerate the embedded UI and run the repository Go, UI, build and spec checks.
  Audit remaining provider references in shipped sources, generated assets and live documents.
