# Chuck v0.33.0 release candidate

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

Architecture review, the release gate, hosted archive verification and publication
remain separate steps. No tag or push is part of preparation.
