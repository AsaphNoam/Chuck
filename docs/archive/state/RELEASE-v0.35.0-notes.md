# Chuck v0.35.0

## Changes

- Browse shared files one folder at a time, navigate a trail and sort by name.
- Agent cards show current activity, with repaired opened tracking and filtered expansion.
- Order project groups with persistent, recoverable placement.
- Launch Chat from the simpler project New agent form.
- Side Chat removes Status and the starting-context choice, with repaired retained
  commands, confirmations, archived promotion and missing-history presentation.
- Codex startup exit diagnostics preserve actionable stderr safely.

All five implementation reviews and repairs are closed through `37cf979c`.
Embedded operating guidance reflects Side Chat and folder navigation. README
installation and command claims and release component pins need no changes.

## Authority and limits

The operator authorized main and annotated v0.35.0 tag publication after closure,
explicitly waived architectural review, and renewed v0.34 Android, Ubuntu and
Side Chat acceptance waivers for this version only. Release CI excludes exactly
v0.35.0/0.35.0 from its architecture receipt step, following v0.29.0. No review
receipt or architectural pass is claimed. Native/provider/device gates remain
accurately owed in ACCEPTANCE-GATES.md. Original dirty checkout and its separate
new commits are preserved. No force pushes.

## Verification

All 2,114 UI tests in 167 files passed after the explicit Side Chat decision guard
repair `a10f9088` (17 focused tests also passed). Combined embed initially exposed
TS18048 in the repaired controls; the explicit presence guard fixed it. `make dist
VERSION=0.35.0` passed, rebuilding embedded assets and the FTS5 binary at `a10f9088`.
Final spec checks, diff checks, both focused agentknowledge variants and all 16
architecture-checker tests passed. These checker tests are not architectural acceptance.
`make test` passed both full Go variants (plain server 544.308s; FTS5 server
456.839s). A redundant earlier run was stopped after its plain pass; the final run
completed successfully. The committed candidate `d0a5303a` rebuilt with clean embed.
The local receipt gate rejected the missing v0.34.0-next.json; this is explicitly
waived for v0.35.0 and is not a pass. Environment: CHUCK_RUNTIME_ROOT unset,
GOCACHE=/private/tmp/chuck-sent-cache, GOFLAGS=-p=1. Logs are retained in shared project resources under `release-v0.35.0/`.
Initial spec validation rejected a malformed closed GROUP-ORDER heading; corrected
before Go suites. Embed waited for the UI verification lock; this was not a build pass.
Hosted publication, assets, checksum, manifest and installation are pending.
