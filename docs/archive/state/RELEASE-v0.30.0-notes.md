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
