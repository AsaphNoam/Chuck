# Offer an explicit bundled Antigravity runtime

**State:** Waiting to start

**Why:** Complete the operator-requested Antigravity expansion.

**Relevant requirements:** [FS-09.R99/A67](../specs/features/FS-09-backends.md#expanded-antigravity-support),
[TS-04.R137](../specs/tech/TS-04-integration-protocols.md#antigravity-integration-by-operation),
FS-09.R68/R75/R88, FS-10, TS-06. INV §§2, 10, 12, 17.

## Outcome

On release targets with an approved distributable runtime the operator can explicitly select Bundled
Antigravity. Installed remains the default and is independently selectable. Settings identifies the
selected source and version; a missing or incompatible selection gives a repair without silently
switching sources.

## Included work

Establish per-target artifact and redistribution eligibility first. Then implement staged assembly,
manifest compatibility and resolver/Settings integration. Validate with local staged releases.

Implementation touches internal/backend/providerexec, internal/release, scripts/release/assemble.sh
and provider source/repair controls.

## Dependencies

Engineering qualification can start now. Inclusion in an archive depends on confirmed permission and
a pinned distributable artifact. Public release is a separate operation.

## How we will know it works

Build a staged package for each qualifying target; verify recorded version/integrity, reject a
missing/wrong-architecture/altered artifact, launch with sparse PATH, switch Installed/Bundled,
update and roll back. Check old-manifest and installed-only upgrade behavior and prove the user's
executable and sign-in survive. Record the distribution blocker by target if permission or artifacts
are missing.
