# Chuck v0.34.0 release candidate

## Upgrading from the last published installer

Use the [installer](../../../README.md#install) once when v0.34.0 is published.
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

## Publisher handoff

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
