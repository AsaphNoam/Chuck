# Chuck — settled handoff through 2026-12-13

## v0.28.0 publication

[v0.28.0](https://github.com/AsaphNoam/Chuck/releases/tag/v0.28.0) was published on
2026-12-03 at `9ca49a5d` with the annotated tag `Release v0.28.0`. Main advanced from
`22d7dc88` to `9ca49a5d` (83 commits). [Release CI](https://github.com/AsaphNoam/Chuck/actions/runs/47184005070)
passed. The downloaded archive matched the manifest and the attached installer matched the
source. The release shipped with ARCH-POST027-1 open under the operator exception. See the
[release notes](RELEASE-v0.28.0-notes.md) and [architecture receipt](../reviews/architecture/v0.27.0-next.json).

The [v0.28.0 main CI run](https://github.com/AsaphNoam/Chuck/actions/runs/47184007186) failed
`TestConversationAnswerContinuesQuestionPause`. CI-QPAUSE-1 diagnosed a fixture that allowed
the normal owner-stall nudge to add a frame during the assertion. `111d17a0` corrected the fixture.
Both Go variants passed in [the hosted Go step on the repaired tree](https://github.com/AsaphNoam/Chuck/actions/runs/49076433648).
