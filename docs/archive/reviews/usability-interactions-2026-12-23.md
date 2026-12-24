# Chuck interaction review, 23 December 2026

Four reviewers exercised all 23 journey families on `main` at `7cd087f1`.
**21 new findings** comprise **11 MAJOR** and **10 MINOR**. No BLOCKER was confirmed.
The [archived handoff](../state/HANDOFF-through-2026-12-24.md#usability-interactions-20261223)
contains each finding's ID, trigger, expected result, observed result, requirement
and evidence. The highest priority is work going to an unintended destination,
loss of saved configuration and on-screen disclosure of a masked value.

## What a user sees

| Interaction | Observed outcome | Evidence |
| --- | --- | --- |
| Revisit four project-wide follow-ups | Send was ready while the recipient was below the fold. With no recipient choice, the first eligible chat got the work. Confirmed at 1024×700 and 1280×720. | [Before Send](</Users/mcnoam/.chuck/project-resources/agentdeck-20261007t221535z/ux-wide-23/main/revisit-default.png>) · [Request target](</Users/mcnoam/.chuck/project-resources/agentdeck-20261007t221535z/ux-wide-23/main/revisit.log>) |
| Change the Tasks filter before opening the form | The first manual task defaulted to the previous project. A future task appeared there, with none in the selected project. Schedule and signal defaults also lagged. Only the task was submitted. | [Form](</Users/mcnoam/.chuck/project-resources/agentdeck-20261007t221535z/ux-wide-23/main/task-selected.png>) · [Stored result](</Users/mcnoam/.chuck/project-resources/agentdeck-20261007t221535z/ux-wide-23/main/task-verify.log>) |
| Save in two Backends tabs | The second creation succeeded alongside the first. The next whole-catalog Save in the older tab deleted the other tab's backend. Repeated three times without artificial delays. | [Independent reproduction](</Users/mcnoam/.chuck/project-resources/agentdeck-20261007t221535z/ux-wide-23/main/conflict.log>) |
| Reveal the first masked value and remove its row | The second value became visible. All test values were dummy strings. No external disclosure was observed. | [Before](</Users/mcnoam/.chuck/project-resources/agentdeck-20261007t221535z/ux-wide-23/main/before-removal.png>) · [After](</Users/mcnoam/.chuck/project-resources/agentdeck-20261007t221535z/ux-wide-23/main/after-removal.png>) |
| Annotate a file alongside chat | At 1024×720 the recipient controls are hidden and Send intercepts pointer attempts. At 1024×900 the footer itself can be scrolled. At 1280×720 the docked controls work. No unintended annotation delivery was observed. | [Short window](</Users/mcnoam/.chuck/project-resources/agentdeck-20261007t221535z/ux-wide-23/main/annotation-1024.png>) · [Wider control](</Users/mcnoam/.chuck/project-resources/agentdeck-20261007t221535z/ux-wide-23/main/annotation-1280.png>) |
| Type a ten-line prompt with the reader open | At 1280×720 the transcript shrank to zero height and the toolbar disappeared. Closing the file restored the draft and actions. | [Clipped](</Users/mcnoam/.chuck/project-resources/agentdeck-20261007t221535z/ux-wide-23/settings/regular-draft-1280.png>) · [Recovered](</Users/mcnoam/.chuck/project-resources/agentdeck-20261007t221535z/ux-wide-23/settings/closed-draft.png>) |
| Widen the file and open quota | The two percentages remained visible without the labels that identify their time windows. This persisted across four appearances. | [Quota panel](</Users/mcnoam/.chuck/project-resources/agentdeck-20261007t221535z/ux-wide-23/settings/resized-quota-1024.png>) |
| Press Back after deleting a completed pipeline run | The timeline and Delete control remained for over 20 seconds despite repeated 404s. Repeating Delete failed. Reload showed the correct unavailable page. | [Stale page](</Users/mcnoam/.chuck/project-resources/agentdeck-20261007t221535z/ux-wide-23/coord/run-deleted-still.png>) · [Reload](</Users/mcnoam/.chuck/project-resources/agentdeck-20261007t221535z/ux-wide-23/coord/deleted2-reload.png>) |

Additional examples include the [nearly invisible cited line](</Users/mcnoam/.chuck/project-resources/agentdeck-20261007t221535z/ux-wide-23/chat/syntax-core.png>),
[permission buttons wrapping vertically](</Users/mcnoam/.chuck/project-resources/agentdeck-20261007t221535z/ux-wide-23/main/approve6.png>),
[missing keyboard highlight](</Users/mcnoam/.chuck/project-resources/agentdeck-20261007t221535z/ux-wide-23/chat/picker-core-moved.png>)
and [blank space beside a selected stage](</Users/mcnoam/.chuck/project-resources/agentdeck-20261007t221535z/ux-wide-23/coord/stage14.png>).
The denser grid issue was isolated to narrow tracks. Approval worked at three columns.
The picker, Archive return, file-type alias, template entry, room focus, duplicate
environment key and launch-receipt cases may need explicit acceptance examples.

## Scope and evidence

The checkout had only documentation changes since the [prior pass](usability-review-run-2026-12-22.md).
This pass ran the real FTS5 `make build` with the existing embedded UI, plus the
prior review's product-identical FTS5, untagged, dev fake-tailnet and fakeacp
binaries. Chromium 153 drove the embedded handlers. Homes, fake executables,
Git worktrees and browser profiles were isolated from the operator. The review
used both fresh and retained review-only history. Signed-in providers were
excluded. Scripted MCP results and fixture quotas exercise the UI and local server.
They cannot qualify provider behavior.

The evidence links are local to the operator's machine in
[`ux-wide-23`](</Users/mcnoam/.chuck/project-resources/agentdeck-20261007t221535z/ux-wide-23/>). See the
[chat and lifecycle log](</Users/mcnoam/.chuck/project-resources/agentdeck-20261007t221535z/ux-wide-23/chat/report.md>),
[settings, history, files and quota log](</Users/mcnoam/.chuck/project-resources/agentdeck-20261007t221535z/ux-wide-23/settings/report.md>),
[coordination log](</Users/mcnoam/.chuck/project-resources/agentdeck-20261007t221535z/ux-wide-23/coord/report.md>) and
[primary review captures](</Users/mcnoam/.chuck/project-resources/agentdeck-20261007t221535z/ux-wide-23/main/>).
The live handoff counts the two independent composer reports once at MAJOR.
The ordinary ten-line case removed both the transcript and pointer actions
without useful feedback. No durable draft loss was observed.

The isolated `TestGroupBrowserFixture` also passed with the current embedded
assets. The [group journey](</Users/mcnoam/.chuck/project-resources/agentdeck-20261007t221535z/ux-wide-23/main/group/report.json>)
and [project-scope journey](</Users/mcnoam/.chuck/project-resources/agentdeck-20261007t221535z/ux-wide-23/main/project-scope/report.json>)
passed 64 checks together. These included dragging onto a collapsed group,
reassignment from the phone, bulk action isolation, individual restore, scoped
group suggestions, keyboard selection and preserving an annotation draft while
hiding outside recipients. The supplementary room control used a stubbed room
response. Actual scripted contributions are covered under J18.

## Journey results

PASS applies only to the listed checks. FAIL includes new findings and identified
recurrences. See the three reviewer logs for branch-level evidence and exclusions.

| Journey | Result |
| --- | --- |
| J1 installation and paint | PASS build, isolated startup, styled setup shell, computed 720px dialog and no desktop console errors. Managed installation SKIPPED. |
| J2 onboarding | PASS missing provider, signed-out and incompatible shims, Check again, Advanced settings in a new tab with the folder retained, invalid and valid paths, explicit launch, setup deferral and reload. |
| J3 launch and conversation | PASS stream and replay, diagram/source, inert markup, file links from chat and a pane, Markdown modes, reload, scroll, images, attachment preview and keyboard editing. FAIL cited contrast, offscreen selection, sibling order and constrained chat controls. |
| J4 permissions | PASS approve, deny, cancellation, timeout, replay, question and auto-open. FAIL dense labels. |
| J5 dashboard | PASS empty and populated projects, collapse, density, pointer and keyboard reorder across reload, stopped ordering, six tabs, four appearances, reduced-motion dialog, focus cycle, draft recovery, pane eviction, lower-row menus, overflow navigation and live group rename. FAIL dense tracks, long composer and sibling order. |
| J6 terminal | PASS xterm input, resize, detach and reattach with a shell shim. Standalone Resume refused without a native session. Native driver qualification SKIPPED. |
| J7 lifecycle | PASS Stop, wake, Resume, model and backend changes, chat ↔ xterm with a session-start hook, retained identity and launch context. Unsupported Codex Terminal remains separate from supported switching. |
| J8 Archive | PASS empty, one and 212 distinct rows, tagged transcript search, untagged fallback, Restore, Resume and scoped search. FAIL both Back paths lose Archive query and paging. |
| J9 Settings | PASS project and role editing, defaults, validation, appearance, notification and task preferences, ordinary stale-save refusal. FAIL five Backends cases covering creation across tabs, masking, model environment editing, duplicate keys and typed effort levels. |
| J10 messaging | PASS scoped deferred and waking mail, Mail and Sent badges, drain, stopped recipient and retained unread state. |
| J11 recovery | PASS server crash, disconnect, reconnect, agent crash with partial history, repeated Stop and selected invalid forms. One busy fixture timed out during shutdown, then recovered. Two idle controls exited cleanly. Cause unconfirmed. |
| J12 durability | PASS history, settings, file edits, unread mail, recovery offers, layout, task states and paired phone after restart. |
| J13 annotation and related Follow-ups | PASS event and diff capture, tray persistence, self, another agent, prefilled launch, archive event delivery and context-link controls. FAIL short overlay, implicit Revisit destination and missing launch feedback. Follow-ups is a supplemental FS-23 surface. |
| J14 pipelines | PASS four-stage authoring, validation, setup/review, workspace confirmation, scripted five-visit repair and completion, legacy route, stop, proposal review/decline/delete, reload and reduced motion. FAIL deleted-run Back and two editor scroll cases. |
| J15 dependent work | PASS empty, create, dependency, admission, park, re-arm, cancel, timed tasks and schedule validation, edit, Pause/Resume and deletion. FAIL project default. |
| J16 attention, budget and worktrees | PASS capacity and waiting, project menus including canvas edges, fork branch tracking, runtime cwd, recreation after moving the checkout away, dirty warning and default Keep. Explicit removal preserved the branch. FAIL authoring defaults after switching projects. |
| J17 drafts | PASS isolated multiline drafts, reload and navigation, file/image recovery, send clearing, newer text retained alongside interrupted queued work. |
| J18 Think Tanks | PASS creation, template save, pause, retry, scripted turns, paused message, allowance end and reload. FAIL post-send focus and scroll. |
| J19 Files | PASS empty, nested, many, hidden, removed, symlink and unsupported cases, keyboard, clipboard, CSV, HTML sandbox, Markdown, tabs, draft recovery and external conflict. FAIL duplicate filters and split-view controls. |
| J20 phone | PASS wrong, declined and approved codes, iPhone install gate, groups, touch hold, runtime cycling and launch, skill insert and exact send after reload, draft isolation, scroll restoration, pull refresh, permission, structured questions, queue, Steer, Cancel, Stop, Resume, rename, theme, disconnect, restart and revoke. Tested 360/390/430 CSS px. |
| J21 CLI | PASS isolated no-dashboard handling, launch, send, Unicode transcript, rename, Stop, archive, restore, search, task result and delete guard. FAIL existing CLI-THINK-TANK-ARGS-1. |
| J22 quota | PASS full-width complete, partial, null, unavailable, empty, failed, expired and Codex displays and keyboard dismissal. FAIL resized disclosure. |
| J23 message actions | PASS Copy, two ordinary edits, Fork, queue capacity, editing, withdrawal, cancellation and restart recovery. FAIL existing USABILITY-EDIT-LIVE-1 recurred on a longer conversation. |

## Interpretation and limits

Earlier scripts had stale labels and assumptions. For the final results use
`main/setup.log` for Advanced, `main/dual.log` for desktop console and group state,
`main/panes.log` for keyboard reorder (13 Right presses moved the card one track),
`main/navigation.log` for phone rename and scroll, `main/phone-complete.log` for
launch and delivery, and `main/restart.log` for pairing recovery and revocation.
The phone's local test certificate caused service-worker script errors. Networked
phone interaction was exercised, offline installation and push were not qualified.
The CLI log's invalid command, unknown names and legacy pipeline exit statuses
were checked against FS-22 before counting failures.

SKIPPED signed-in providers and real sidecars, official bundles and installation,
native Finder, physical clipboard/drop and IME behavior, iTerm2/tmux, real devices,
tailnet, sleep and push. Unexercised combinations include the entire CLI inventory,
every form and federation operation, 121-run pagination, mixed provider and delegated
pipeline stages, exhaustive recovery and schedule clock behavior, room concurrency,
all attachment and archive variants, and live quota continuation. Prior results
remain separate. No release, repair or push is implied. Next owner is
`/fix USABILITY-INTERACTIONS-20261223`.
