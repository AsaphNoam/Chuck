# Chuck v0.30.0 release notes

## Changes since v0.29.0

- Desktop and phone chats queue up to five follow-ups. Waiting messages can be edited or
  withdrawn individually, and undelivered text and attachments remain recoverable.
- The desktop dashboard orders stopped agents by their latest message. Desktop chat shows
  subscription quota beside context usage, and shared uploads open in a read-only file viewer.
- Chuck supports setup with an installed Antigravity executable and independently qualifies
  individual operations. The release contains no Antigravity executable. Signed-in, native and
  redistribution checks remain on the [acceptance list](../../features/ACCEPTANCE-GATES.md).
- The first upgrade from v0.29.0 uses this release's installer. After that, the stable `chuck update`
  command retains update and rollback ownership. Application rollback preserves the database.
  Return to a compatible release with the stable command if v0.29.0 cannot open the newer schema.
  [Upgrade and rollback instructions](../../operator-cli.md#first-upgrade-to-the-supporting-release-layout)

## Scope and acceptance

On 2026-12-22, the operator authorized v0.30.0 with the physical Android keyboard acceptance
for SKILL-PICK-IME-1 waived for this version. The finding remains open and physical device
evidence is still owed. All other architecture and release checks apply. The standalone website
review and unrelated investigations remain separate work.

Release component pins carry forward Node 22.22.0, Claude ACP 0.115.1+chuck.1,
Codex ACP 2.13.0+chuck.1 and direct Codex 0.172.0.

## Local preparation

On the candidate based on `851c18d2`, `make test` passed both Go variants with Go 1.26.6,
`CHUCK_RUNTIME_ROOT` unset, `GOFLAGS=-p=1`, a writable isolated cache and loopback access.
`cd ui && npm test` passed all 1,735 tests with Node 22.23.1. The installed dependency metadata
matched the UI lockfile. The 12 architectural gate tests passed. `make dist VERSION=0.30.0`
passed with a fresh locked UI install, and the local binary reported version 0.30.0 with
`sqlite_fts5`. The generated embedded index matched the tracked one. The first sandboxed Go
attempt encountered loopback bind refusals and was stopped in favor of the complete run above.

The build emitted npm audit advisories for the unchanged UI lockfile. The full audit summary
reported 29, including three critical; the production-dependency audit reported ten, including
five high and zero critical. Counts describe dependency metadata. Applicability to the shipped
application requires separate evidence. Build and audit logs are in shared resources under
`release-v0.30.0/`.

## Final candidate and publication

The [prepared review](../reviews/architecture/v0.29.0-next.json) covered `150635e0`.
`8c8e39e7` repaired stale recovery pages and indexed active queue and recovery receipts.
Both Go variants, all 1,737 UI tests, the FTS5 distribution build and independent checks
passed on the repaired product inputs. ARCH-POST029-4, the Switch verification and refusal
side effects, remains open. [Fix evidence](../reviews/architecture/v0.30.0-prepared-fix-evidence.md)

[v0.30.0](https://github.com/AsaphNoam/Chuck/releases/tag/v0.30.0) published on
2026-12-22 at 07:23:26 UTC from `45f50ed38e9b3bd5cd84f90d6ee1cbb71a238abd`.
Main advanced from `ebaea186` by 167 commits in the same atomic push as the annotated
tag `Release v0.30.0` (`af14146df68bc01861ea507ec69ecfb840f0d3b8`). Origin's main,
tag object and peeled tag matched. The existing analytics commit `25cf1f84` entered Git
history with main. The separate Pages deployment source is `gh-pages`.

[Release CI](https://github.com/AsaphNoam/Chuck/actions/runs/50998189250) passed the
architecture gate with the Android exception, pinned assembly, release transaction checks,
fresh archive installation and publication.

The downloaded `chuck-0.30.0-darwin-arm64.tar.gz` is 445,757,996 bytes. SHA-256
`023dfd7274a197972f1cb2587f6b8802f05fb50c7f69aa1bc45519cbdc8d601a` matched both
the public manifest and the GitHub asset digest. The manifest and installer downloads also
matched their GitHub digests. The installer bytes match the tagged source. The runtime
manifest records native Claude 2.1.337 alongside the pinned components above and has no
Antigravity entry. Go build metadata confirmed Darwin arm64 and `sqlite_fts5`.

## Failed and owed checks

- **RELEASE-BOOTSTRAP-MODE-1.** On an Apple-silicon host the documented `bash install.sh`
  invocation failed before download. The file downloaded without execute permission, and
  the installer tried to execute that path after taking the install lock. A byte-identical
  executable copy installed into a fresh isolated application root with `--non-interactive
  --no-start`. The stable command reported 0.30.0 at `45f50ed3`. The active runtime's binary
  and manifest matched the archive, and the isolated Chuck home and shell profile retained
  their original contents. The workaround is to run `chmod u+x install.sh` before invoking
  `./install.sh`. Main fixed this after publication.
  The released installer is unchanged. [Closure](../../features/HANDOFF.md#current-position)
- **CI-AGY-CONFIG-1.** Linux main CI failed `TestAntigravityConfigConsentAndCatalogOwnership`.
  The launch fixture returned `provider_executable_missing` before the `source_invalid`
  assertion. The failed Go step prevented later checks on that runner. [Main CI](https://github.com/AsaphNoam/Chuck/actions/runs/50998213575)
  A disposable fixture executable on main fixed this. [Hosted main CI on `4ccae237`](https://github.com/AsaphNoam/Chuck/actions/runs/51011489668)
  passed specs, both Go variants, the architecture gate tests and vet.
- **CI-FIRSTCHAT-BUNDLE-1.** The same run's only failure recurred the v0.29.0 first-chat UI
  check (1,736 of 1,737 passed). The test reads the provider one commit before the default
  replaces the automatic preselection. Under controlled timing the product still selects Claude.
  The test-only repair in `181256b1` waits for the final provider. The [hosted retry](https://github.com/AsaphNoam/Chuck/actions/runs/51016873884/attempts/2)
  passed specs, both Go variants, the architecture gate tests, vet, the UI suite and the UI build.
  All 10 first-chat tests passed. Attempt 1 failed an Antigravity withdrawal test before the UI
  suite. The retry passed on the same commit, and the cause of the first failure is unconfirmed.
- **SKILL-PICK-IME-1.** Physical Android keyboard evidence remains owed under the v0.30.0-only
  waiver. Other device, signed-in provider and redistribution gates remain open under
  their existing owners. [Acceptance gates](../../features/ACCEPTANCE-GATES.md)
