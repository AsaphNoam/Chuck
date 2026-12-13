# Chuck v0.29.0 release notes

## Changes

- Desktop Follow-ups captures chat passages and file annotations for later Revisit. Claude and
  Codex sidecars can formulate items from captured context.
- Chat adds native rewind for Edit and cursor-based **Fork from here** for supported sessions.
- The managed adapters move to Claude ACP 0.115.1 and Codex ACP 2.13.0 with Codex 0.172.0.
- Phone chat reads older history ahead of **View more** and keeps the live tail stable during
  recovery. Desktop and phone chat consolidate consecutive thinking and tool activity.

## Release scope and exceptions

On 2026-12-13 the operator authorized publication of v0.29.0 with architecture
verification waived for this version. The v0.28.0-next receipt retains its
incomplete review status and original evidence. The physical Android
keyboard check (SKILL-PICK-IME-1) remains open.

The waiver applies to the architecture gate. The release build, archive,
manifest and fresh-install checks remain required.

The [review queue](../../features/HANDOFF.md#review-queue) retains the project header search dialog,
Copy image, group rename, and desktop New agent navigation reviews. Remaining packaged provider,
desktop and phone checks are in [ACCEPTANCE-GATES.md](../../features/ACCEPTANCE-GATES.md).

## Publication

[v0.29.0](https://github.com/AsaphNoam/Chuck/releases/tag/v0.29.0) published on 2026-12-13 at
06:43 UTC from `79bd249a` with the annotated tag `Release v0.29.0`.
[Release CI](https://github.com/AsaphNoam/Chuck/actions/runs/49077456253) passed release
transaction tests and a fresh FTS5 install that reported v0.29.0 at `79bd249a`.

The downloaded `chuck-0.29.0-darwin-arm64.tar.gz` is 445,028,001 bytes. Its SHA-256 is
`ab4269e5f2e2ff8945dea7d97c94b9066d0c4429641a2c275029dfc39773d0fb`, matching the public
manifest and GitHub asset digest. The archived manifest records the patched Claude ACP
0.115.1+chuck.1 and Codex ACP 2.13.0+chuck.1 components. The attached `install.sh` matches
the tagged source.

Both Go variants passed in [main CI for the tagged commit](https://github.com/AsaphNoam/Chuck/actions/runs/49077455834).
The hosted UI suite had one failure (1,645 passed). The first-chat bundle selection test
expected the provider to switch to Claude and read Codex. The clean local UI suite passed all
1,646 tests, the focused first-chat rerun passed all nine tests, and the versioned build passed.
The hosted failure remains open as CI-FIRSTCHAT-BUNDLE-1.
