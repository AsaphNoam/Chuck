# Chuck — settled handoff through 2026-11-26

What v0.26.0 settled. Not a live queue.

## v0.25.0 publication

[v0.25.0](https://github.com/AsaphNoam/Chuck/releases/tag/v0.25.0) was published on 2026-11-22
at `74699ab6` ([notes](RELEASE-v0.25.0-notes.md)).
[Release CI](https://github.com/AsaphNoam/Chuck/actions/runs/44996541049) passed; the downloaded
archive's size and SHA-256 matched the manifest, and the installer was attached. The operator
authorized shipping with QUOTA-DISMISS-1 open; it was fixed on main before v0.26.0.

## Post-v0.25.0 architecture review

The [receipt](../reviews/architecture/v0.25.0-next.json) records the combined source review at
`1edbe326`. ARCH-POST025-1 (Must fix: a client leaving Stop's journal wait could leave quota
continuation due) was closed by `992725bd`. Coverage updates cover the later README,
`check-specs.sh` (CHECK-CONTRACT-1) and release-notes commits. ARCH-POST025-2/3/4 stayed open as
Worth fixing.

## v0.26.0 release decision

On 2026-11-26 the operator authorized tagging and publishing v0.26.0 with the three review-queue
units (phone pull-up refresh, invariant inventory maintenance, streamlined developer workflows),
ARCH-POST025-2/3/4 and AUTH-TRUST-3 open. Nothing agent-facing changed in the range.
