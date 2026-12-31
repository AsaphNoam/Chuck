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
Hosted publication and post-publication verification are complete below.

## Publication and installation

[Release](https://github.com/AsaphNoam/Chuck/releases/tag/v0.35.0) is published at
`fc2478e38be3f6c657b519ccacb864f3599389af`, annotated tag
`fdfa28f949d386ce576e0883822010dbbf8883b7` (`Release v0.35.0`).
Main advanced 27 commits atomically from `041843c3`, without force push.
The original dirty checkout, its branch and separate commits were preserved.

[Release CI](https://github.com/AsaphNoam/Chuck/actions/runs/53049049941) passed:
Mac assembly, current Antigravity check, fresh installation, Ubuntu 24.04/26.04
x64/ARM64 verification, complete asset verification and public publication.
The architecture receipt step was skipped under the exact-version waiver.
[Main CI](https://github.com/AsaphNoam/Chuck/actions/runs/53049051767) passed adapter
preparation, specs and both Go variants, UI tests, embed/build and the remaining verification steps.

All seven public assets were downloaded. Each SHA-256 matched GitHub's published
digest. The installer matched tagged source. `release verify-assets` passed all
three targets against the tagged revision, including archives and manifests.

| Archive | Bytes | SHA-256 |
| --- | ---: | --- |
| chuck-0.35.0-darwin-arm64.tar.gz | 96726723 | `00d4770742551e2a84ed9f798b48f747230e4345d7ffefc92fe99ecbb3b0ab4f` |
| chuck-0.35.0-linux-amd64.tar.gz | 103466752 | `912852200d58e57b68729d256daf9d7976dc133deaee0db30a0ac894b29b40ac` |
| chuck-0.35.0-linux-arm64.tar.gz | 101211965 | `87190fdbbdf92e90a5f61ac3c3837e96c1a3a2f05819e5c23c295e8b74709fab` |

On Apple silicon, the public installer upgraded isolated v0.34.0 application and
data roots to v0.35.0. Rollback restored the v0.34.0 binary, and `update --yes`
returned to v0.35.0 at `fc2478e3`. The loopback dashboard returned HTTP 200 before
upgrade, after upgrade and after updating forward. The home marker survived and
SQLite integrity_check returned ok. The database advanced from schema 116 to 119.
Rollback restores the application binary and preserves the migrated database;
it does not restore schema 116. The v0.34.0 dashboard cannot open that newer home;
use `chuck update --yes` to return to a compatible release. The old dashboard was
not run against the newer database. No signed-in provider or physical-device acceptance is claimed.
All isolated dashboards were stopped. Logs and CI snapshots are retained in shared
resources `release-v0.35.0/`; no unrelated release work was performed.
