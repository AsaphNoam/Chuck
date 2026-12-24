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

The database moves from migration 103 to 106. v0.30.0 and earlier cannot open it afterwards.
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
- **Release gate:** its 12 tests passed. At that point the gate refused the candidate; the
  Android waiver below came later. With its exception added, all 13 tests pass.

No release archive was assembled locally. Hosted CI does that. Logs are in shared resources
under `release-v0.31.0/`.

## First unpublished hosted run

The [release workflow](https://github.com/AsaphNoam/Chuck/actions/runs/51638905730)
ran on 2026-12-24 from `05b25236` with version 0.31.0 and no tag. The run as a whole failed, because
the Mac job stopped at the release gate. SKILL-PICK-IME-1 was the only finding it named. No Mac
archive was built, and the publish job was skipped. The independent Ubuntu jobs all passed:

| Archive | SHA-256 | Installed and used on |
|---|---|---|
| `chuck-0.31.0-linux-amd64.tar.gz` | `7b6651b0330f8288f59a1a86d03269d8ae2acb0f52607984d53b38b02a513d8a` | Ubuntu 24.04.5 and 26.04.1, x64 |
| `chuck-0.31.0-linux-arm64.tar.gz` | `d85c58e0e7f25bcbcf45f94462c12c16bd36699eb01e6e0e90c396f441702c25` | Ubuntu 24.04.5 and 26.04.1, ARM64 |

Each job ran the piped installer, packaged adapters and providers, full-text search, dashboard and
fake-provider journey, then the release and CLI Go suites. A tagged run builds new archives, so
these checksums identify only the tested ones. [Main CI](https://github.com/AsaphNoam/Chuck/actions/runs/51638910631)
passed on the same commit. Logs and manifests are in shared resources under
`release-v0.31.0/ubuntu-preflight-51638905730/`.

## Complete unpublished hosted run

The [second release workflow run](https://github.com/AsaphNoam/Chuck/actions/runs/51659001273)
passed on 2026-12-24 from `395ac313` with version 0.31.0 and no tag. Every job passed, and only the
step that creates the GitHub Release was skipped.

| Archive | SHA-256 | Installed on |
|---|---|---|
| `chuck-0.31.0-darwin-arm64.tar.gz` | `53001eb1e55357d7baf85c46afa6b10da26c87ccb4e46d0f4ce86ef9b9e1d12a` | macOS 15, Apple silicon |
| `chuck-0.31.0-linux-amd64.tar.gz` | `376fa12df45f07d41b76cbfe2ba6dfa5d098c767ec5a0f20a8a1d271248ceba6` | Ubuntu 24.04.5 and 26.04.1, x64 |
| `chuck-0.31.0-linux-arm64.tar.gz` | `094a354930e9bda13c118ef7cffb18527f56b53e886ec46fd56bffabfcc7c4a4` | Ubuntu 24.04.5 and 26.04.1, ARM64 |

- **Mac:** the release gate passed under the Android exception. The archive was assembled and
  installed into empty roots, the installed command reported 0.31.0, and existing data was kept.
  The release and CLI Go suites passed. Update and rollback were not exercised with this archive.
- **Ubuntu:** all four install jobs repeated the checks from the first run.
- **Complete asset set:** the `publish` job collected the three archives, their manifests and
  `install.sh`, then reported `verified 3 release targets for 0.31.0`. This is the same check a
  tagged run makes before publishing.

The Mac job needed six attempts. GitHub had no Mac runner for the first five, which ran no steps.
The Ubuntu jobs ran once. An earlier run, 51658943090, was started on `05b25236` by mistake and
cancelled; it is not evidence. [Main CI](https://github.com/AsaphNoam/Chuck/actions/runs/51659000306)
passed on `395ac313`. A tagged run builds new archives, so these checksums identify only the tested
ones. Logs and manifests are in shared resources under
`release-v0.31.0/full-preflight-51659001273/`.

## Checks waived for this release

On 2026-12-24 the operator waived these checks for v0.31.0 only. None of them has been run, and
all remain owed in the [acceptance gates](../../features/ACCEPTANCE-GATES.md).

- **Android keyboard (SKILL-PICK-IME-1).** The skill picker repair has not been confirmed on a
  physical Android phone. The finding stays open, and the release gate excepts it for this
  version alone.
- **Ubuntu.** Desktop install and first-run setup, access over SSH from another computer, and
  signed-in Claude and Codex use have not been checked on x64 or ARM64.

## Publication

[v0.31.0](https://github.com/AsaphNoam/Chuck/releases/tag/v0.31.0) published on 2026-12-24 at
22:23:36 UTC (2026-12-25 local) from `ceefb78fd54a477d071775785c84d8a81f25bf30`. Main advanced
from `395ac313` by two documentation commits in the same atomic push as the annotated tag
`Release v0.31.0` (`78e5991f08a79b967ad3c65fe2d7575e8576b09e`). GitHub reports it as the latest
release. The release page includes a public summary, database-upgrade warning and verification
limits, with a link to these detailed notes.

The [tagged release run](https://github.com/AsaphNoam/Chuck/actions/runs/51675041580) passed on its
first attempt: the receipt gate under the Android exception, Mac assembly and fresh installation,
both Ubuntu assemblies, all four Ubuntu install jobs, and the check of all three targets before
publishing. [Main CI](https://github.com/AsaphNoam/Chuck/actions/runs/51675041462) passed both Go
variants, vet, the UI suite and the UI build on the same commit.

| Published archive | Bytes | SHA-256 |
|---|---|---|
| `chuck-0.31.0-darwin-arm64.tar.gz` | 446,280,075 | `e619af3a13df63dbde88ae813a2390151cde82dc03f00e9b69f2763910b646b9` |
| `chuck-0.31.0-linux-amd64.tar.gz` | 476,630,253 | `e6e13d28115f0e616ba8f0738ad331c1fd7d11e2a2689838b7e3f5803e49b704` |
| `chuck-0.31.0-linux-arm64.tar.gz` | 477,540,167 | `11a47bfb55004d08f93663ddcc7af87f512ad4e0af25cf13636f5efe26b34aea` |

Each public manifest matches GitHub's size and digest for its archive. The public `install.sh`
matches the tagged source. The Linux archives were not downloaded again after publication.

**Mac upgrade.** On an Apple-silicon Mac (macOS 15), using only published files and isolated roots:

- Published v0.30.0 was installed and its dashboard started once.
- The public installer put v0.31.0 over it. `chuck update --rollback` returned to 0.30.0, and
  `chuck update --yes` moved forward to 0.31.0 again.
- The v0.31.0 dashboard answered over HTTP after both upgrades. No agent was launched.
- The database moved from migration 103 to 106 and passed its integrity check. As documented,
  v0.30.0 refuses to open it.
- The Chuck home marker, shell profiles and the machine's real installation were unchanged.
- The installed binary is Darwin arm64 with `sqlite_fts5` at `ceefb78f`. Component versions match
  the pins above, with native Claude 2.1.337 and no Antigravity entry.

Earlier drafts of these notes said migration 104. The architecture repairs in `5b8f2167` added 105
and 106. Logs are in shared resources under `release-v0.31.0/publication-51675041580/`.

## Still required

The waived Android and Ubuntu checks above remain owed.

The [WSL 2 matrix](../../features/ACCEPTANCE-GATES.md#wsl-2) and the remaining signed-in provider,
device and redistribution checks stay with their owners in the
[acceptance gates](../../features/ACCEPTANCE-GATES.md). Physical Finder folder drag and
live-provider ZIP extraction are also unverified.
