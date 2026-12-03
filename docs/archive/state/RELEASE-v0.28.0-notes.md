# Chuck v0.28.0

Version confirmed by the operator.

- Agents can ask you questions. Choice, text and secret fields appear as a card in the chat, on the
  phone, in **Needs you** and in Web Push, and `chuck agent questions|answer|skip-question`
  answers from the terminal. An unanswered question is skipped after five minutes.
- Google Antigravity CLI is available as an opt-in supervised chat backend, added from Settings.
  See **Release scope and exceptions** for its known limit.
- OpenHands has been removed from Chuck.
- Typing `@` offers the project's shared files, and sent mentions open in the file viewer.
- Agent Files open in the file viewer, and the phone has a full-screen file reader that also opens
  file links from the transcript.
- The scoped project header puts Files and New agent first, with grid layout and other actions in
  a popover and **More** menu.
- Ungrouped agents have scoped Stop and Archive actions.
- Each live Thinking disclosure toggles independently, and early child thoughts nest correctly.
- Subscription quota shows the amount left in local time. The phone shows the 5-hour quota as a
  health bar, and weekly-only subscriptions omit the 5-hour row.
- Attach files is now a paperclip icon button. The phone's bottom refresh indicator eases into view.
- Fixes: Stopping a background task after resume no longer returns 404; refused startup settings
  are redacted; shared paths with spaces are quoted; Files switches keep unsaved drafts and reader
  Back/Forward navigation works again; the grid popover keeps focus; phone conversation recency
  orders messages within the same second.

## Release scope and exceptions

On 2026-12-03 the operator approved publishing v0.28.0 with architectural finding ARCH-POST027-1
open: “Antigravity is fine as is, we can fix it later if required, push the new release.” The
architectural gate still runs. Its exception covers only this finding, only for v0.28.0 after
v0.27.0 (TS-06.R36). ARCH-POST027-2 to -8 were repaired and verified before release.

Known Antigravity behavior: `agy` 1.5.20 permission requests do not prove that a Chuck tool call
comes from Chuck's MCP server. Chuck therefore keeps every such request on ordinary approval.
Under ordinary approvals an unattended Antigravity agent cannot report task results without a
person approving. Signed-in checkout use covered start, prompts, model readback, resume history,
command allow/deny and Stop cleanup.

Not verified: the packaged, signed-in FS-09.A56 run, unattended task settlement and the
unrelated-server control. ARCH-POST027-1 remains open and these checks remain owed.

## Publication

Published on 2026-12-03 at `9ca49a5d` ([release](https://github.com/AsaphNoam/Chuck/releases/tag/v0.28.0)).
[Release CI](https://github.com/AsaphNoam/Chuck/actions/runs/47184005070) passed, including the
architectural gate under the exception, the release transaction tests and the fresh install. The
downloaded `chuck-0.28.0-darwin-arm64.tar.gz` is 326,188,633 bytes with SHA-256
`3a8e50bde81092cdce30a5029378b76e48d8e245ad1548895f3a86233f931f8b`, matching `manifest.json`.
The attached `install.sh` matches `scripts/release/install.sh`.
[Main CI](https://github.com/AsaphNoam/Chuck/actions/runs/47184007186) failed on the same commit
in `TestConversationAnswerContinuesQuestionPause` (CI-QPAUSE-1, open). Native, provider and device
gates, including the FS-09.A56 Antigravity proof, remain owed.
