# Chuck v0.32.0 release notes

Prepared 2026-12-26. Not tagged or published.

## Changes since v0.31.0

- Codex can ask a question and keep working. Answers reach the running turn. If the turn has
  finished, answering asks before starting a follow-up. Clicking a question notification opens
  its exact card, and question notifications stay up longer.
- The desktop Think Tank room keeps the discussion, goal and composer in view, with one card per
  participant. New Think Tank has a simpler setup, and files or commands inserted from a
  workspace name that workspace. An agent's Think Tank tab shows each room's status and
  remaining turns.
- **View more** on the phone can load a conversation back to its start.
- Untagged code blocks wrap and keep readable contrast.
- Lowering the task limit takes effect before the next task starts. Tasks, follow-ups, quota
  continuations and Think Tank turns recover from more failures and restarts.
- Cancel works before a message reaches the provider. Steer retries, queued messages and unsent
  attachments survive more interruptions, including edits from another tab.
- Antigravity setup reads CLI help from either output stream
  ([#11](https://github.com/AsaphNoam/Chuck/issues/11)).
- Internal ownership of agent lifecycle, chat, provider, conversation and server services was
  reorganized.

The database moves from migration 106 to 110. v0.31.0 and earlier cannot open it afterwards.
Rollback preserves the database, so return to v0.32.0 or later with the stable `chuck update`
command. [Upgrade and rollback](../../operator-cli.md#first-upgrade-to-the-supporting-release-layout)

Reload dashboard tabs left open across the upgrade. A v0.30.0 tab can misreport an image Send
that is waiting on quota (ATTACH-WAKE-1).

## Scope

The operator approved v0.32.0 and pushing main and its tag. The candidate starts from `5ded3f10`
in an isolated checkout. Uncommitted specification, fixture and handoff work in the main checkout
is excluded, as are the untracked `website.zip` and `dist/`. The website is not deployed.

Component pins are unchanged: Node 22.22.0, Claude ACP 0.115.1+chuck.1, Codex ACP 2.13.0+chuck.1
and direct Codex 0.172.0. The release contains no Antigravity executable.

The embedded operating guidance now distinguishes blocking and asynchronous questions and names
the CLI follow-up consent flag (FS-18, TS-11.R1/R8). Chuck's agent-facing tool definitions did
not change in this range.
