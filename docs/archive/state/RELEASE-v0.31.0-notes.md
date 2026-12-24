# Chuck v0.31.0 release notes

## Changes since v0.30.0

- Chuck installs, updates and rolls back on Ubuntu 24.04 and 26.04 LTS, desktop or server, on
  x64 and ARM64. The same installer command selects the right build. The Mac archive and its
  update path are unchanged.
- Windows 11 users can run Chuck in Ubuntu on WSL 2 and open the dashboard in a Windows browser.
  [Setup guide](../../wsl.md). Windows walkthroughs have not been run.
- The New Agent dialog shows backend, model, effort, Fast mode and persona without opening
  Advanced. Project tabs show how many of their agents are busy.
- Folders can be dropped into a chat and arrive as ZIP attachments.
- A message interrupted by a quota limit stays pending while Chuck continues automatically, so
  Chuck no longer invites a duplicate Send. The quota banner clears once work resumes.
- Drafts survive more cases, including template edits, Settings, queued messages and
  follow-ups. Ready tasks start in the order they became ready, including after a restart.
- Desktop queue notices are skipped when a message is delivered at once. Phone report links that
  use an absolute path open. Downloading and running the installer now works as documented.
- Repairs close 53 findings from three usability reviews.

The database moves from migration 103 to 104. v0.30.0 and earlier cannot open it afterwards.
Rollback preserves the database, so return to v0.31.0 or later with the stable `chuck update`
command. [Upgrade and rollback](../../operator-cli.md#first-upgrade-to-the-supporting-release-layout)

A dashboard tab left open across the upgrade can misreport an image Send that is waiting on quota.
Reload the tab after upgrading (ATTACH-WAKE-1).

## Scope

The operator approved v0.31.0 and its eventual publication. The chat runtime restyle is withdrawn
and [paused](../../ready-changes/chat-runtime-band.md). The standalone website is excluded: its
tracked files are unchanged since v0.30.0, and nothing in this preparation touches or deploys it.

Component pins carry forward: Node 22.22.0, Claude ACP 0.115.1+chuck.1, Codex ACP 2.13.0+chuck.1
and direct Codex 0.172.0. Node checksums are now pinned for both Linux platforms as well. The
release contains no Antigravity executable.

The embedded operating guidance gained folder attachments, pending quota input, dashboard access
on hosts without a browser, and the Mac-only limit on Open in Finder (FS-18, TS-11.R1/R8). The
start-time wording for non-Mac hosts landed earlier in the range.

## Local preparation

All checks ran on 2026-12-24 on the candidate based on `e4f94307`, on an Apple-silicon Mac with Go
1.26.6, Node 22.23.1, `CHUCK_RUNTIME_ROOT` unset, `GOFLAGS=-p=1` and a writable isolated cache.

- **Go, untagged:** every package passed through `make test`, after its spec checks.
- **Go, `sqlite_fts5`:** every package passed, in parallel parts rather than one `make test` pass.
  The repeated FTS5 half of `make test` was stopped once those parts covered it. The server suite
  ran as three `go test` parts covering all 902 tests: 896 passed and 6 skipped (live-provider,
  manual browser and non-Mac cases). A first attempt ran the compiled test binary directly and
  failed 17 tests. Outside `go test`, fixtures that build helpers downloaded a Go toolchain into
  their temporary homes. All 17 passed in the complete rerun through `go test`.
- **UI:** all 1,809 tests passed on `e4f94307`. That result is reused, because no UI source,
  dependency or configuration changed afterwards.
- **Build:** `make dist VERSION=0.31.0` passed. The binary reports 0.31.0 with `sqlite_fts5`, and
  the generated embedded index matches the tracked one.
- **Release gate:** its 12 tests passed. The gate itself refuses the candidate for now (below).

No release archive was assembled locally. Hosted CI does that. Logs are in shared resources
under `release-v0.31.0/`.

## Open before tagging

- The independent architectural review of the prepared commit. Its receipt is
  `v0.30.0-next.json`. Until it exists the release gate refuses the candidate.
- **SKILL-PICK-IME-1.** The physical Android check is owed. Its waiver covered v0.30.0 only, so
  the gate also refuses v0.31.0 until the check passes or the operator grants a new waiver.
- **Ubuntu.** No x64 assembly has run. The [Ubuntu gates](../../features/ACCEPTANCE-GATES.md#ubuntu-lts-releases)
  are owed before the first published Ubuntu release, starting with an unpublished hosted run.

The [WSL 2 matrix](../../features/ACCEPTANCE-GATES.md#wsl-2) and the remaining signed-in provider,
device and redistribution checks stay with their owners in the
[acceptance gates](../../features/ACCEPTANCE-GATES.md). Physical Finder folder drag and
live-provider ZIP extraction are also unverified.
