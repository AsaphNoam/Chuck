# Chuck — settled handoff through 2026-12-22

## Prior releases

[v0.29.0](https://github.com/AsaphNoam/Chuck/releases/tag/v0.29.0) published on
2026-12-13 at `79bd249a`. The annotated tag and main (`165ec198..79bd249a`) were
pushed together. [Release CI](https://github.com/AsaphNoam/Chuck/actions/runs/49077456253)
passed under the v0.29.0 architecture waiver. The downloaded archive, manifests and
installer were verified. Both Go variants passed in the
[main CI run](https://github.com/AsaphNoam/Chuck/actions/runs/49077455834). Its
first-chat bundle selection test failed and remains in the live investigation list.
See [v0.29.0 release notes](RELEASE-v0.29.0-notes.md).

The [post-v0.26.0 receipt](../reviews/architecture/v0.26.0-next.json) passed for
v0.27.0. The [prepared v0.28.0 review](../reviews/architecture/v0.27.0-next.json)
covered `55f258ec`. ARCH-POST027-2 through -8 were repaired. On 2026-12-09 the
operator accepted Antigravity's ordinary-approval scope for ARCH-POST027-1
(TS-04.R117). The [pre-preparation v0.29.0 review](../reviews/architecture/v0.28.0-next.json)
covered `0622c467`. Its receipt remains incomplete under that version's waiver.

## v0.30.0 preparation and repair

Preparation committed at `150635e0`. The fresh architecture review committed at
`4daecb00`. `8c8e39e7` repaired recovery pagination and bounded the queue and offer
reads against retained history. `45f50ed3` recorded the independent fix evidence
in the original [receipt](../reviews/architecture/v0.29.0-next.json). The release
gate passed with the sole v0.30.0 Android waiver. The live handoff retains the
Switch verification finding and the Android acceptance obligation.
[Review evidence](../reviews/architecture/v0.30.0-prepared-evidence.md) ·
[Fix evidence](../reviews/architecture/v0.30.0-prepared-fix-evidence.md) ·
[v0.30.0 release notes](RELEASE-v0.30.0-notes.md)
