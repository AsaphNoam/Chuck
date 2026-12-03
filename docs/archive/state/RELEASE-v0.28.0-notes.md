# Chuck v0.28.0

Version confirmed by the operator. Tagging is pending verified closure of the architectural findings.

- Agents can ask you questions. Choice, text and secret fields appear as a card in the chat, on the
  phone, in **Needs you** and in Web Push, and `chuck agent questions|answer|skip-question`
  answers from the terminal. An unanswered question is skipped after five minutes.
- Google Antigravity CLI is available as an opt-in supervised chat backend, added from Settings.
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
