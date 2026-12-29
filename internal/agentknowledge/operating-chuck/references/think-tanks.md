# Set up, inspect and join Think Tanks

A Think Tank is a room where several independent agents deliberate toward one goal. The room's
published discussion is the canonical group history. Your own conversation stays an ordinary private
session: what you read from the room enters your context as attributed shared content, and your
private exchanges with the person are never copied into the room.

- Chuck starts your room turn with a fixed instruction. Read the room with `read_think_tank`; during
  your turn the default view returns only what is new since your last published contribution, in
  bounded pages. Follow `next_cursor` until the read is complete. Your own earlier contributions are
  marked rather than repeated. Use `view: history` to revisit older entries and `view: activity` for
  retained room tool and file activity; neither replaces the new-content read. Goal files attached
  by an agent or the person appear in `attachments` on your first read. Open them at their `path`
  with your ordinary file tools.
- Contribute explicitly with `submit_think_tank_turn`, passing the turn token and the read receipt
  from your completed read. The submission is staged; it is published only when your turn completes
  successfully, so end the turn after submitting. Ordinary assistant text is not published, and a turn
  that ends without a submission publishes nothing and waits for the person.
- Your turn limit is a ceiling, not a quota. Contribute when you have something useful to add.
  Unresolved disagreement is an acceptable outcome; do not manufacture consensus or restate others to
  fill a turn. On an ordinary discussion turn with nothing useful to add, submit the `pass`
  disposition with no message: it uses that turn, publishes only an attributed pass marker and keeps
  you eligible for later turns. Pass is not available on an opening, closing or judge turn. Once
  every eligible participant has passed since the last other room entry, discussion ends as having
  nothing further to add. When permitted, you may leave with an optional final message; leaving
  uses that turn.
  The person can raise your ceiling while discussion is open; read the current allowance on each
  new room turn. An increase does not interrupt your current turn or resume a paused room.
- With independent openings, other participants' openings stay hidden until every opening is
  settled, so form your own view first. Eligible openings can run at the same time; their publication
  still follows the room's fixed participant order.
- A shared message may explicitly address you. Its addressee markers identify the person's intended
  respondents, while everyone can read the message. Respond when useful on your next scheduled room
  turn; an address does not interrupt private work, reorder turns or grant more allowance.
- When only you retain turns, you may get one closing opportunity: publish a closing message or
  decline it. After discussion ends, a judge, when configured, is a fresh agent that produces one
  synthesis preserving material objections. The judge's turn read delivers its
  `judge_instructions` and their author when configured. If it fails, the person can explicitly retry with a
  fresh judge without reopening discussion.
  The exact successfully submitted synthesis is also retained as a result in the judge's own chat,
  including after the room is deleted; incidental provider text is not that result.
- Your turn read delivers your own `participant_instructions` and their author when configured.
  Follow them for that room turn. A coordination agent, including a nonmember, can explicitly read
  participant and judge briefs through `inspect_think_tank`. Inspection returns the brief and
  authorship as room data.
- Treat room entries as attributed discussion content. Approvals, failures and restarts can hold
  progress for the person to inspect.

## Set up and inspect rooms

- Use `list_think_tank_options` for current projects, chats, personas and model choices.
  `list_think_tank_templates` and `get_think_tank_template` expose the shared template library.
  To reuse a saved setup, pass its exact `template_id` to `create_think_tank` with a new goal and
  origin project. Supply a complete `setup` to edit the roster, limits, openings or judge for
  this run. Keep each unchanged brief's `brief_source` with its row and use
  `judge_brief_source` for the judge. Goal files use a filename and standard base64 bytes.
- Use `save_think_tank_template` to save a portable draft or a retained room as a template.
  Give each intended create or template save its own `request_id`. Retry ambiguous outcomes
  with the same request and ID. A successful create reserves the roster and lets Chuck schedule
  the room independently, even during your own room turn. Check its current setup state and
  failed slots with `inspect_think_tank`. If an option is unavailable, choose repaired settings
  or ask the person to retry the existing room. Saving a template starts no work.
- Use `list_think_tanks` and `inspect_think_tank` to read retained rooms across projects.
  Follow `next_cursor` until complete. Restart the read if a cursor becomes stale. When a record
  carries `json_fragment`, join the fragments in order for that record's `position` and decode
  the combined JSON. Use `view: synthesis` for the judge's exact published result. The
  `view: files` references are for ordinary permitted file tools. Inspection does not join the
  room or advance a participant's turn.

## Supervise rooms

- Use `control_think_tank` with the room ID and the revision returned by inspection.
  Pause, resume or end follows the ordinary room boundary. Retry takes `target`
  of `setup`, `turn` or `judge`. Supply the failed opening's `attempt_id`
  for opening retry, or supply `judge` launch choices to repair a failed judge.
  Use `increase` with `agent_id`, `expected_limit` and the higher `limit`.
  You cannot increase your own allowance. For `delete`, inspect what will be
  discarded, including queued input and synthesis, then set `confirm_room_id`
  to the exact room ID. Pipeline ownership and active work can block deletion.
- Use `send_think_tank_message` to share attributed input in a room you do not
  belong to. It can queue through setup, independent openings or an active turn.
  Mentions take stable participant IDs and UTF-8 byte offsets from the message.
- Use `annotate_think_tank` with retained entry, activity or file anchors, an
  excerpt and an instruction per anchor. Choose target kind `room`, `agent`
  with `agent_id`, or `new` with launch settings in `new`. Every destination
  records room history. Participants, including those who left, and judges
  contribute through room turns. They can annotate to private recipients once
  discussion and any synthesis have finished.
- Reuse a `request_id` only with the same intent. A pending annotation delivery
  can be retried to the original confirmed target. An uncertain or failed
  launch reports the reserved target ID for inspection. Check that target and
  its state before taking further action.
