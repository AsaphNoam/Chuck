# Chuck v0.34.0

## Published 2026-12-30

[Release](https://github.com/AsaphNoam/Chuck/releases/tag/v0.34.0) at `041843c3`,
annotated tag `634b28c6` (Release v0.34.0), pushed atomically with 33 commits on main.
The [receipt](../reviews/architecture/v0.33.0-next.json) covers the independent review
and ARCH-POST033-1 repair. The final clean main clone passed make test, make dist
VERSION=0.34.0, diff checks and the architecture gate with the Android exception.
The binary reported 041843c3 and the embed stayed clean. The 2,075 UI passes below
apply unchanged. No UI source, dependencies or flags changed after preparation.

[Release CI](https://github.com/AsaphNoam/Chuck/actions/runs/52799918295) passed
Mac installation, Antigravity, Ubuntu 24.04 and 26.04 on both architectures,
asset verification and publication. [Main CI](https://github.com/AsaphNoam/Chuck/actions/runs/52799921409)
passed adapter preparation but failed plain Go on the Codex resume diagnostic.
Later verification steps were skipped. See CI-034-CODEX-1 in the
[live findings](../../features/HANDOFF.md#review-findings). Logs are in project
resources under `release-v0.34.0/`.

All seven public assets were downloaded. The installer matched the tagged source.
Release verify-assets passed for the tagged revision. Each archive matched its
manifest and GitHub digest.

| Target | Bytes | SHA-256 |
|---|---:|---|
| darwin-arm64 | 96726860 | `c8b9b93211a422dfe41724e22034d88bced61949fbbbdd38a24e31c35fdf3d61` |
| linux-amd64 | 103454003 | `3be4caf5c632a3230ca48f973fdb50be3c98beacc10e71ce46bef8ae0ce9ecab` |
| linux-arm64 | 101206778 | `d4625d83277c3d793f97187d81ec7328ed0f346563f52a5921badf2a1b55a645` |

On Apple silicon with isolated application and data roots the public installer
upgraded 0.32.0 to 0.34.0. Rollback restored the 0.32.0 binary, then update --yes
returned to 0.34.0. The loopback dashboard responded before and after upgrade and
after updating forward. Migration 110 advanced to 116, integrity checks passed and
the home marker survived. The old dashboard was not run against the newer schema.
The UI dependency install reported 30 npm advisories including three critical.
Their applicability to shipped code was not assessed.

## Upgrading from the last published installer

Use the [installer](../../../README.md#install) once for v0.34.0.
The v0.32.0 updater expects bundled provider CLIs. Install and sign in to your
provider separately and confirm the executable under Settings → Backends.
The [v0.33.0 changes](RELEASE-v0.33.0-notes.md#changes-since-v0320) are included.
That tag did not produce an installer.

The dashboard upgrades the database from schema 110 on v0.32.0 to 116.
Rolling back the application preserves the upgraded database. Older dashboards
cannot open it. Use `chuck update` to return to a compatible release.
See [upgrade and rollback](../../operator-cli.md#first-upgrade-to-the-supporting-release-layout).

## Changes since the v0.33.0 tag

- Open a persistent Side Chat on desktop or paired phone while the parent keeps
  working. The side agent shares the checkout and can edit files. Use Follow Parent
  for new context, Status for a progress report, or Promote to agent to continue
  independently. Chats keep separate drafts, permissions and history. You can
  direct annotations to a side chat and recover interrupted submissions.
- Hover over desktop messages for times and reply durations. The calculation
  follows the initiating input through Steer, mail wakes, annotations and replay.
- Antigravity checks the model family and thinking level together on launch and
  resume. Ambiguous replies stop the launch before prompting.
- The Codex background Stop patch applies with GNU patch. Ubuntu CI exercises
  the same pinned adapter preparation as release assembly.

## Historical preparation handoff

The base is the public v0.33.0 tag at `c3870f84`. Preserve it. The 29 commits
through `b996b0cd3946f23c042656506ce094adcebecae4` include Side Chat through
`1a34ed9a`, timestamps through `666c432f`, Antigravity through `d0f8c43a` and
the adapter repair in `926b2b88`, `6846b5ad` and `b9479a73`. Preparation adds
release records, upgrade guidance and embedded operating guidance. Exclude all
pending drafts, test fixture edits, website.zip and dist/. Private Node 22.22.0,
Claude ACP 0.115.1+chuck.1 and Codex ACP 2.13.0+chuck.4 retain their pins.

The review queue is empty. The operator waived physical Android keyboard
verification for SKILL-PICK-IME-1 and Ubuntu desktop, SSH and signed-in checks
on x64 and ARM64 for this version only. The operator also deferred signed-in
packaged Claude and Codex Side Chat and the physically paired phone journey for
this version only. The finding and [outstanding checks](../../features/ACCEPTANCE-GATES.md)
remain open, including WSL 2 and signed-in Antigravity.

Preparation ends at the committed candidate. An independent combined architectural
review must cover that commit. Resolve any blocking findings and require
`node scripts/check-architectural-review.mjs --release-tag v0.34.0` to pass on
the final committed tree. The publisher must reconcile all additional commits
before tagging or pushing. Hosted macOS and Ubuntu assembly, checksums, manifests,
installation and upgrade verification remain outstanding.

## Local verification on 2026-12-30

On isolated main at `b996b0cd` with the preparation edits, `make test` passed
spec checks and both Go variants. The UI suite passed all 2,075 tests in 161
files. `make dist VERSION=0.34.0` rebuilt the UI and FTS5 binary with no tracked
embed change. The binary reported 0.34.0 at the pre-commit revision. All 16
architectural gate tests passed. These tests exercise the checker itself.

On Apple silicon the signed agy 1.6.6 probe listed 25 models and confirmed
gemini-3.6-flash / medium on launch and native resume using a placeholder key.
Shared adapter preparation passed the pinned patch and contract checks locally.
Logs are in project resources under `release-v0.34.0/preparation-b996b0cd/`.
