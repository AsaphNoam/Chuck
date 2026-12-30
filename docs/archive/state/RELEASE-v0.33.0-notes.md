# Chuck v0.33.0 publication attempt

**Blocked on Ubuntu assembly.** No v0.33.0 installer was published. v0.32.0 remains current.

## Upgrading from v0.32.0 or earlier

Run the [new installer](../../../README.md#install) once when v0.33.0 is published.
The older updater expects bundled provider CLIs. Install and sign in to Claude Code,
Codex or Antigravity separately. Check the executable in **Settings → Backends**.
Chuck uses it on the next start. A change of CLI version can affect native session resume.

The database moves from migration 110 to 113. After migration, v0.32.0 and earlier
cannot open it. Rolling back Chuck preserves the database and your installed CLIs.
Run `chuck update` to return to a compatible release. See
[upgrade and rollback](../../operator-cli.md#first-upgrade-to-the-supporting-release-layout).

## Changes since v0.32.0

- Agents can inspect, create and supervise Think Tanks, save shared templates and
  annotate discussions. Room entries identify who contributed them.
- Antigravity setup can import models from the installed CLI during first chat.
  Chuck gives repair guidance when an installed provider cannot perform an action.
- File tabs keep the selection in view after resizing or reordering. Larger text
  files can be previewed beyond the 2 MiB editing limit. Dense sources open at
  the cited line.
- Chat settings open in place. Markdown code blocks support wrapping and in-block
  controls. Answered questions stay readable on narrow phone screens.
- Installation and update explain GitHub quota refusals. Internal server changes
  separate agent execution, room progression, tasks, quota and follow-up handling.

## Preparation scope

The isolated checkout starts at `9a63406d` on 2026-12-30, 106 commits after v0.32.0.
Uncommitted work and website artifacts in the original checkout are excluded.
The release keeps private Node 22.22.0, Claude ACP 0.115.1+chuck.1 and Codex ACP
2.13.0+chuck.4. The direct Codex CLI pin is removed. The embedded operating guidance
covers installed executable selection and Think Tank setup, inspection and controls
(FS-18, TS-11.R1/R8).

The review queue is empty. The operator waived physical Android keyboard verification
for SKILL-PICK-IME-1 and Ubuntu desktop, SSH and signed-in checks on both CPU families
for v0.33.0 only. The finding stays open. See [outstanding acceptance checks](../../features/ACCEPTANCE-GATES.md)
for WSL 2, physical devices, installed providers and other manual checks.

## Publication attempt on 2026-12-30

Combined review at `a777b3e7` closed all eight findings through `bd69a877` and
the [verified receipt](../reviews/architecture/v0.32.0-next.json). The release gate passed
under the Android waiver. On clean `c3870f84`, both Go variants in `make test` and
`make dist VERSION=0.33.0` passed with unchanged embedded assets. The unchanged UI
reused 2,062 passing tests from `9a63406d`. The built binary reported 0.33.0 at `c3870f84`.

The atomic push advanced main by 110 commits from `70488dcd` to
`c3870f84b266511b5aafeda0cb4722f5b1f25dfe` and created the annotated tag
`Release v0.33.0` (`179f846fb9eadcea6943188b063ffa074962821a`). Remote refs verified.

[ARM64](https://github.com/AsaphNoam/Chuck/actions/runs/52744112903/job/163244418149)
failed and [x64](https://github.com/AsaphNoam/Chuck/actions/runs/52744112903/job/163244417987)
was canceled after the same rejected Codex background Stop hunk. Ubuntu install
verification was skipped. Local macOS patch applied steering and Stop to a copy of the
published v0.32.0 adapter with all three SHA-256 pins matching, including final
`337b29b2d3664cfc87a3902a62eb779d47d9f707b9cf6a63a1ebf5de968e157c`.
The isolated v0.32.0 dashboard passed at migration 110. Public v0.33.0 archives,
checksums, manifests, upgrade and rollback remain unverified. Logs are in project
resources under `release-v0.33.0/publication-c3870f84/`.

[Main CI](https://github.com/AsaphNoam/Chuck/actions/runs/52744125064) passed at the tagged
commit. [Release diagnostics](https://github.com/AsaphNoam/Chuck/actions/runs/52744112903/job/163252363591)
confirmed that GitHub could not allocate a macOS arm64 runner. No Mac steps ran.
The release workflow failed and skipped publication. The later patch repair and CI
coverage in `926b2b88` and `6846b5ad` are outside the tag.
