# Usability journeys and evidence

The [usability-review skill](../../.agents/skills/usability-review/SKILL.md) defines scope,
severity and reporting. Use the [browser setup](BROWSER-SETUP.md) for isolated fixtures.

## Journey matrix

Use this index to spot gaps. Start from what a person is trying to accomplish. Choose
your own route, combine journeys and follow surprises. One continuous session can cover
several goals. The IDs let specs, evidence and findings refer to the same experience.

For a broad review, account for every family and check for current surfaces missing from
the index. For a focused review, use the relevant rows only. Consult the applicable FS
acceptance items for precise expectations, including any required sequence or fixture.
The spec references below are starting points. Current specs govern if examples drift.

| ID | User goal | What matters in Chuck |
|---|---|---|
| J1 | Open Chuck for the first time | Real build and startup, a styled shell with computed styles and no browser console errors. FS-10, FS-12. |
| J2 | Get to a first chat or come back later | Actionable missing CLI or login guidance, recovery, folder selection, launch and saved configuration. FS-04, FS-09. |
| J3 | Work through a conversation | Launch, live status, streaming, readable diagrams and replay, file citations, editing, attachments and completion. FS-01, FS-03. |
| J4 | Decide whether an agent can proceed | Approval, denial, cancellation, configured deadlines and questions agree across UI and runtime. FS-03. |
| J5 | Supervise several agents on the dashboard | Project identity, status and context, running order and stopped recency, drag feedback, groups, layout persistence, pane focus, automatic opening and draft recovery. FS-02, FS-12. |
| J6 | Work in a terminal agent | Typing, resizing and reconnecting preserve input and output. FS-07. |
| J7 | Stop, resume or switch an agent | Identity, model, prompt and extra directories agree with the intended launch in both UI and process. FS-01, FS-09. |
| J8 | Find and resume earlier work | Archive and project search, paging, returning from a result and restoring the right conversation. Exercise FTS5 and untagged fallback for Archive search. FS-05. |
| J9 | Configure Chuck | Roles, projects, backends, provider connections and preferences remain editable. Controls respond, partial edits stay intact, errors are visible and saved changes preserve unrelated values. FS-04, FS-08, FS-09. |
| J10 | Coordinate several agents | Mail, wake and deferred delivery, unread state, scoped context sharing and revocation. FS-06, FS-15. |
| J11 | Recover from an interruption or refusal | Disconnected and reconnected state, a crashed agent, invalid input and repeated actions leave an understandable next move. FS-01, FS-02. |
| J12 | Return after a server restart | Reuse state accumulated during other journeys. Compare layout, agents, history, mailbox and unfinished work with their promised recovery behavior. |
| J13 | Assign feedback and revisit work | Live and archived selections, diff lines, retained drafts, project-wide Follow-ups, recipient choice and actual delivery to existing or new agents. FS-13, FS-23, FS-24. |
| J14 | Build and supervise a pipeline | Templates, Chucky proposals and consent, runtime choices, workspaces, approvals, repair visits, run history, stage links and recovery. FS-14, FS-03.A26. |
| J15 | Arrange dependent or scheduled work | Project targeting, prerequisites, visible waiting and admission, parked or interrupted tasks, retry, schedules and cancellation. FS-16. |
| J16 | Manage project work and capacity | Live attention and task filters, concurrency limits, project menus, worktree creation, checkout recovery and informed archive choices. FS-02, FS-16, FS-19. |
| J17 | Leave and return to unfinished messages | Two chats keep separate drafts across navigation and reload. Accepted sends clear only the submitted draft. FS-03.A19. |
| J18 | Facilitate a Think Tank | Room and template setup, participant identity, turn limits, pause, operator messages, retry, restart, independent rooms and deletion. FS-21. |
| J19 | Browse shared project files | Folder and type filters, readable previews, navigation, inaccessible or removed entries, sandboxed HTML, Copy path and native reveal. FS-11. |
| J20 | Control Chuck from a phone | Pairing and revocation, project navigation, chat and decisions, working while connected and recovering after interruption, installation guidance. FS-20. |
| J21 | Operate Chuck from the CLI | Isolated homes, no dashboard, agent and archive operations, tasks and pipelines, invalid arguments, exit codes and confirmation guards. FS-22. |
| J22 | Understand usage and recovery | Desktop and phone quota labels, missing or stale values, resets and continuation status. FS-01, FS-09, FS-20. |
| J23 | Correct or redirect a message | Repeated Edit, Fork availability, queue, withdrawal, Steer and cancellation preserve the intended conversation. FS-01, FS-22. |

Exercise the empty state of collections in scope. First use has exposed failures
that populated fixtures hide. Choose other states to suit the user goal.
For ideas when a path seems exhausted, see [optional exploration examples](USABILITY-EXPLORATION.md).

## Targeted static leads

Code, fixture shapes, styles and external CLI assumptions can suggest where to look.
Verify the consequence in the running product before reporting a usability finding.

## Execution and evidence

Give independent reviewers user goals, scope and enough fixture information to run
safely. Use separate homes and ports. Let each reviewer choose how to explore.
The primary reviewer validates and deduplicates findings.

Record `PASS`, `FAIL`, `BLOCKED(reason)` or `SKIPPED(reason)` for the branches exercised
or accounted for. Distinguish browser observations, scripted behavior and live-provider
evidence. Mark credential-dependent branches without credentials as skipped. Keep
[native and device gates](ACCEPTANCE-GATES.md) distinct from emulation.

For each finding give the journey, location, severity, fixture, reproduction steps,
expected and observed behavior, consequence and evidence path. Cite the FS acceptance
ID where applicable. For visual failures capture the affected viewport and appearance.
Include keyboard, theme, motion or resize conditions when they affect the result.

Reproduce material failures and independently confirm blockers. Mark unconfirmed
observations separately. Keep passing evidence compact and state which branches
remain untested. A single successful path cannot establish a whole feature passed.

## Maintenance — the matrix must track the product

When an FS adds or changes user-facing browser acceptance, keep the corresponding
goal and references current in the same change. Keep detailed acceptance procedures
in the owning specs and regression checks.
