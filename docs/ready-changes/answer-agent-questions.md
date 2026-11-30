# Answer agent questions

**State:** Paused
**Why:** Operator request (2026-11-30): support Claude's and Codex's question features without new
adapters. Behavior confirmed 2026-12-01, including a five-minute wait that then skips and reading
Codex's `_meta.codex.isSecret`.
**Relevant requirements:** FS-03.R124–R130/A98–A101, FS-20.R63/A35, FS-22.R14/A11,
TS-04.R118 (amends R62's elicitation exclusion for form mode), TS-03.R97, TS-02.R71, TS-08.R183,
TS-13.R33; INV §2/§5/§8/§14/§15/§16/§18/§19/§22/§23

## Outcome

When an agent asks a structured question, the person can answer or skip it in the desktop chat, on
a paired phone or from the CLI. This covers Claude's `AskUserQuestion`, Codex's
`request_user_input`, tool-server forms and Claude's refusal-fallback offer. An unanswered
question is skipped after five minutes, so the agent never stays paused indefinitely. Codex asks
only in Plan mode or when its own configuration enables its default-mode question feature, and
Chuck changes neither.

## Included work

- The runtime question gate and the `elicitation.form` capability (TS-04.R118).
- Events, `pending_questions`, `POST /question`, the notification and the CLI (TS-03.R97).
- Journal redaction (TS-02.R71).
- The shared `QuestionCard` (TS-08.R183).
- The phone allowlist, attention and push (TS-13.R33).

**Not included:**
- URL or sign-in elicitation;
- Codex Plan or collaboration mode switching;
- Claude option previews;
- AIR custom-answer rendering, which means Codex has no **Other**-only answer;
- adapter patches.

Suggested slices:
1. Runtime gate with fake-ACP tests.
2. HTTP, events and CLI.
3. Desktop card.
4. Phone, push and attention.
5. Credentialed provider gate.

## How we will know it works

FS-03.A98–A101, FS-20.A35 and FS-22.A11. A101 is the credentialed Claude and Codex run with the
pinned, unpatched adapters. It goes in ACCEPTANCE-GATES.md if a credentialed run is not available
when the work finishes.

## State and ownership

A pending question is process-lifetime runtime state. The runtime's shared permission and
question registry owns it, as described in TS-04.R118. The journal holds only the request and
resolution events.

| State | Restart | Stop or cancel | Owner replaced | Input refused or failed | Quota or timeout hold | Late callback from previous owner |
|---|---|---|---|---|---|---|
| **Pending** (peer request withheld, `waiting_input`) | The process ends and no waiter is restored. The reader folds the request as **Cancelled**. | Resolves **cancelled** in the registry, by kind. Cancel sends `{action:"cancel"}` before `session/cancel`. Stop signals the process first, then resolves the question, so the peer may get no answer. The card shows **Cancelled**. | Runtime switch or resume ends the old process. The exit drain resolves it as **cancelled**, and the new session starts with no question. | A `422` keeps it pending and unchanged, with the field marked. A `409` cannot occur while it is pending. | The five-minute timer resolves it **timed_out**. Chuck sends `{action:"decline"}`, and the card shows **Skipped — no answer in 5 minutes**. Quota evidence recorded while a question is held settles at turn end. | A `$/cancel_request` whose id matches resolves it **withdrawn**, Chuck answers `-32800`, and the card shows **Withdrawn**. A frame whose id does not match is ignored. |
| **Resolved** (claimed once) | No effect. The journal shows the outcome. | No-op. | No-op. | A late answer returns `409` and changes nothing. | A timer that fires after the claim is a no-op. | A late `$/cancel_request` or a late peer frame is ignored, because the id is no longer held. |
| **Unrenderable** (declined at admission) | Not applicable. | Not applicable. | Not applicable. | Chuck sends `{action:"decline"}` and one **Question not shown** notice. No card is shown. | Not applicable. | Not applicable. |

Three more paths are defined:
- **The turn ends while a question is held.** The question resolves as **withdrawn**, and Chuck
  answers `{action:"cancel"}`.
- **The `question_request` record fails to commit.** Chuck declines the question at once, logs
  it and shows no card.
- **The journal append fails at resolution.** Chuck still answers the peer and reports the
  failure through TS-03.R73's non-transcript surface. The journal shows **Cancelled** even though
  the agent got the answer (TS-02.R71). Withholding the answer would leave the agent paused with
  no legal move.

A `POST /permission` with a question id, or a question answer with a permission id, returns
`409` and claims nothing.

## Known limits

- **Claude's refusal-fallback retry.** It changes the model, so Chuck must record the model from
  the adapter's model-category `config_option_update` (TS-04.R118).
- **Codex's own expiry racing a Submit.** The card can show **Answered** while Codex has already
  continued with no input. This is accepted and documented.

## Waiting on

The operator needs to choose how Codex's **Other** answer works:
- **(a) Standard only, as drafted.** A Codex choice question always takes one of its options,
  with an optional note.
- **(b) Approve two more vendor `_meta` fields,** `_meta.jetbrains.air.customAnswer` and Codex's
  `questionId`, so a Codex answer can be free text alone.

A design review of the drafts ran on 2026-12-01. Its findings are folded into the specs above,
and none remain open.

