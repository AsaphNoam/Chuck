# FS-05 — Session archive, search, resume & tracking

**Status:** Current
**Code:** `internal/archive/`, `internal/index/`, `internal/state/` (sessions, tracked_files, tracked_commands), `internal/server/` (`archive.go`, `resume.go`, `files_commands.go`, `sessions.go`), `ui/src/features/archive/`, `ui/src/components/chat/FilesTab.tsx` · **Journeys:** J7, J8
**Absorbed:** exact source mapping in the [phase archive manifest](../../archive/phases/README.md)

## 1. Purpose

Every session Chuck has ever run — active or stopped — is durably recorded, browsable, and
searchable, and any inactive session can be resumed with its history and composed config restored.
Alongside each session, Chuck rolls up the files the agent edited and the shell commands it ran.
This spec governs the archive list/search surface (`GET /api/archive`), resume-from-archive, the
read-only transcript view of an archived session, and the per-session file/command tracking tabs. It
does **not** cover live launch/stop/switch (FS-01), the live chat panel (FS-03), or config federation
resume semantics (FS-08).

## 2. Behavior

Requirements are user- and API-observable. R-item numbering is continuous through §4.

### 2.1 Archive listing

- **R1 — retired 2026-07-29:** The flat all-session response is superseded by R36's project-grouped
  response and its per-project agent rows.
- **R2 — retired 2026-07-29:** Flat-row ordering is superseded by R36's group and agent-row ordering.
- **R3 — retired 2026-07-29:** Flat-list active filtering is superseded by R36's all-session corpus
  filtering before project grouping.
- **R4.** `results` is always a JSON array, never `null`, including for an empty archive (an empty
  archive returns `{"total":0,...,"results":[]}`).

### 2.2 Search

- **R5 — retired 2026-07-25:** Whole-session FTS documents and their cross-turn matching semantics
  are superseded by R25; retaining them made indexing cost grow with the complete transcript.
- **R6.** On a build compiled **without** the `sqlite_fts5` tag (the shipped no-FTS5 fallback path),
  search transparently falls back to a metadata `LIKE` substring filter over name, role, project,
  backend, group and model (the metadata the FTS document carries), with AND semantics across terms. Transcript content is not searchable in this build; the
  query still returns correctly-filtered metadata results rather than an error. The fallback also
  triggers on a tagged binary whenever the FTS5 module is reported missing at runtime.
- **R7 — retired 2026-07-25:** Whole-session `matched_in` projection is superseded by the
  document-scoped rule in R26.
- **R8.** On the FTS5 path, a transcript-matching result carries `snippet`: a short excerpt of the
  matched transcript content with an ellipsis marker. The fallback path returns no snippet.
- **R9 — retired 2026-07-25:** Phrase parsing is retained by R27 with an explicit document boundary.

### 2.3 Result limits & pagination

- **R10 — retired 2026-07-29:** Flat-list paging is superseded by R36's independent group and
  per-project agent paging; its limit validation remains part of the replacement contract.

### 2.4 Resume from archive

- **R11.** `POST /api/sessions/{id}/resume` on an inactive, non-archived session re-attaches a runtime under the
  same stable `agent_id`, restoring the session from its frozen snapshot: `cwd`, `system_prompt`,
  `skip_permissions`, `add_dirs`, the last upstream session id (so the agent CLI continues the same
  logical conversation), and the frozen launch/federation config. Backend, model, and interface are
  taken from the live identity row (which switch-runtime keeps current), with optional request-body
  overrides.
- **R12.** After resume, the prior transcript is intact and the session's tracked files, commands,
  messages, and search index continue to accumulate under the same `agent_id` rather than starting a
  new session.
- **R13.** Resuming an already-running session returns `409 conflict`; resuming a session id with no
  persisted snapshot returns `422 validation`; an unknown `agent_id` returns `404 not_found`.

### 2.5 Archived transcript viewing

- **R14.** An archived session opens in a **read-only** archived view that renders its recorded
  transcript (user prompts, assistant text, tool calls, tool results, file diffs, permission requests) via
  `GET /api/sessions/{id}/transcript`, with no composer and no ability to send a prompt. The view
  exposes a Resume control (R11). An `active` session instead opens the live chat panel (FS-03).
- **R42 — An unreadable archived transcript says so.** When the transcript read returns
  `404 not_found`, the view states that no session with that id exists and offers no Resume or
  Restore. When a known session's read returns no events, the view states that its transcript is
  unavailable while keeping Resume/Restore. Any other read failure shows its message with Retry.

### 2.6 File & command tracking rollups

- **R15.** For each session, `GET /api/sessions/{id}/files` returns every distinct file path the
  agent touched, each with `edit_count`, first/last transcript seq, first/last timestamp, a
  `has_diff` flag, and `diff_refs` (references to the diff events for that file). Files are ordered
  most-recently-touched first. The list is always an array, never `null`.
- **R16.** `GET /api/sessions/{id}/commands` returns every shell command the agent ran, each with
  `command`, transcript `seq`, timestamp, `tool_call_id`, `exit_status`, and `exit_error`, ordered
  newest-first. The list is always an array, never `null`.
- **R17.** Tracking has two sources. Chat (ACP) sessions capture file edits from file-editing tool
  calls and diff events, and commands from command-running tool calls, with tool results updating a
  command's exit status. Terminal sessions capture the same via `POST /api/hook`
  (`CaptureHookFile`/`CaptureHookCommand`), which allocates a synthetic seq when the hook omits one.
- **R18.** The session's `files_touched` and `commands_run` rollup counts reported in the archive
  agent rows (the R1 listing and the R36 project-detail/search results) reflect the
  distinct tracked-file count and tracked-command count. The chat path refreshes them at turn
  boundaries; the hook path refreshes them directly on capture.
- **R19.** Both requests return `404 not_found` for an unknown `agent_id`.
- **R20.** Both Files and Commands lists are exposed in the chat panel as tabs; their contents are
  copyable by the user. (Desktop Files placement superseded by R54.)

- **R37.** A tracked-file row (R20) and a transcript diff's file heading
  (FS-03.R2) each open that file in the chat file viewer (FS-03.R52) instead of presenting its path
  as inert text. The row keeps its existing Copy and Diff actions and the heading keeps the diff's
  own content and line-selection behavior (FS-13.R4); the path becomes an additional affordance
  rather than a replacement. Opening is subject to the same containment and refusals as any other
  file link (FS-03.R55), so a tracked path recorded outside the session working directory, or a file
  since deleted, states that reason rather than opening. Tracking capture, path form, ordering,
  rollup counts, and the R15–R19 endpoints are unchanged.

- **R38** — Runtime-native child activity and background commands contribute to the
  parent agent's existing Files and Commands projections, never separate tracking identities. A
  canonical tool name and validated runtime diff/file metadata may strengthen classification and
  change statistics, but provider summary metadata never fabricates a transcript diff whose patch
  was not supplied. Replayed load/fork pages and reconstructed background-task lifecycle are
  de-duplicated by their stable session/tool/task identity so one provider event produces at most
  one tracked edit or command. Reasoning and ignored plan updates contribute nothing to tracking,
  rollups or search. A call whose input arrives later (TS-04.R98) is classified from that input: it
  names a file not yet tracked without counting a second edit, and records or corrects that call's
  single command row; the ACP `execute` kind with a `command` input counts as a command.


- **R40 — Command tracking survives tab removal.** FS-03.R80 and FS-20.R42 supersede
  R20's Commands-tab promise. Files remains visible and copyable; Commands is removed from desktop
  and phone agent conversations. R16–R19's capture, endpoint, ordering and archive rollup counts,
  retained records and transcript activity are unchanged. No deletion or migration is introduced.
- **R54 — Desktop Files opens in the file viewer.** Supersedes R20's desktop tab placement
  (operator request 2026-12-02). The desktop agent conversation has no Transcript/Files tab bar;
  a tab bar remains only to reach a Think Tank or Terminal view. A **Files** button beside the
  header's context meter opens the file viewer beside the conversation on a pinned, unsortable
  **Files** tab at the right end of the tab strip (FS-03.R146). R56 owns how it lists
  files, with the same Copy, Diff and open actions.
  Opening a file from it selects that file's tab; selecting **Files** again returns to the list.
  The list's **Close** or a second press of the button hides the list, returning to the selected
  file or hiding the viewer when no file is open; file tabs are never closed by it.
  An old `?tab=files` address opens the transcript with the list shown. The phone conversation is
  unchanged.

- **R56 — Desktop Files shows folders, one at a time.** (Operator request 2026-12-30.) The list
  still holds only the files this agent touched. It opens on their top folders, grouped by where
  they live: the working directory under its own name, the project's **Shared folder**, and
  **Other locations**. Folder rows, joined folders, the trail (from **All files**), names with the
  full path on pointing, keyboard movement and focus follow FS-11.R12, with names in alphabetical
  order. File rows show their edit count, replaced by **Diff** (where one exists) and **Copy path**
  while the row is pointed at or focused; without a hovering pointer both stay visible.
  **Search files** matches the tracked path across every folder and gives each match a short
  location. Opening a file and returning to **Files** keeps the folder, search and scroll position
  for as long as that agent's page is open. A folder with no files left falls back to the nearest
  one that has some. The phone list is unchanged.

- **R41 — Search covers the conversation only.** Transcript search documents contain only
  conversation text: user prompts and their attachment names, assistant replies and image names, and
  annotations. Tool names and arguments, tool output, file edits (paths and contents), permission
  requests and errors are not indexed, so a term that appears only in them finds nothing. File and
  command tracking (R16–R19) is unchanged. Documents written before this rule keep their content
  until `chuck reindex` rebuilds the archive index.

### 2.7 Offline reindex preservation

- **R43 — Repair preserves usable conversations.** `chuck reindex` remains an offline
  archive/search/tracking repair. A failed or interrupted repair cannot remove a previously usable
  session snapshot, replace its latest native conversation identity with an older recorded identity,
  or reset its last confirmed effort/fast settings. After restart or an explicit rerun, a preserved
  session can still use the existing Resume path with its frozen setup and original conversation;
  repair does not substitute a new provider conversation. A repaired session exposes a complete
  replacement or its preserved prior data, never a knowingly partial replacement presented as usable.
- **R44 — Missing input is not evidence of deletion.** A missing/unreadable canonical
  transcript or an absent source directory cannot by itself remove stored session data. Report the
  affected conversation identity and preserve its previous usable archive/Resume data. If the whole
  transcript root is unavailable while stored archive data exists, fail without replacing it.
  A genuinely empty home remains an empty no-op. Reindex is not a pruning/deletion operation and
  cannot report an incomplete repair as successful completion. Rebuild healthy conversations while
  retaining each failed conversation's complete prior session/search/tracking data; report the
  failures by identity and return a nonzero exit. A retry repairs available sources without requiring
  the operator to delete preserved data first. Print the ordinary completion message only when the
  repair fully succeeds.
- **R45 — Preserve the existing repair boundary.** Repair uses the current local Chuck
  home and command; it starts no agent/provider turn and does not rewrite or delete canonical
  transcripts, provider history, attachment copies, project resources or agent/project archive flags.
  Existing search capability and document boundaries, tracking attribution and native Resume
  rules remain in force. No online repair, new UI/API, automatic replay or new retention policy for
  conversation sources is introduced.

### 2.8 Project chat search

- **R46 — Project search entry.** A compact Search chats field (placement superseded by R55) beside the name on a
  desktop project's scoped dashboard searches that project's chat names, session metadata and
  R41's conversation text. Typing lists results (in R55's dialog) without replacing or filtering
  the dashboard grid. Results contain one row per matching chat with its name, running/stopped/
  archived state and a matching excerpt when conversation text matched. Other projects never enter
  this result set; the global Archive remains available for cross-project search.
- **R47 — Current chats lead.** Matching non-archived chats precede archived chats;
  within non-archived results, currently running chats precede stopped chats. Search relevance
  orders each of those groups, then recent activity and stable chat identity break ties. A merely
  busy or waiting state does not change the group. This priority applies before result limiting,
  rather than sorting only whichever results happened to fit the first page.
- **R48 — Open the actual match.** Choosing a conversation-text result opens its
  ordinary live/stopped chat or read-only archived transcript at the passage supplying the displayed
  excerpt, expands any containing collapsed turn and visibly identifies that passage. It does not
  land at an unrelated end-of-turn marker. The target survives a direct-link reload; arriving live
  content does not pull the reader back to the latest message. Metadata-only matches are labelled
  as such and open the chat normally without claiming a transcript location. Opening never starts,
  resumes, restores or otherwise changes chat lifecycle.
- **R49 — Search feedback and recovery.** The field and results support keyboard
  focus, arrow-key selection, Enter to open and Escape to dismiss. Clearing the field dismisses
  results. Loading, no matches and failed search are distinct states; failures retain the query and
  offer Retry. An old query or project's delayed response cannot replace the current results.
  If a previously returned target is unavailable, show that reason and offer to open the chat
  normally; never silently claim to have revealed the matching excerpt.
- **R50 — Existing data boundary.** Search is a read-only local operation over
  already retained session/conversation data; it changes neither transcript contents nor retention.
  Tool activity remains excluded by R41. R51–R53 define project search's matching, compatibility
  and freshness; R25–R30's ordinary Archive contract remains unchanged. Phone search, typo
  correction, semantic topic retrieval and cross-turn term aggregation are outside this change.
- **R51 — Partial words reuse the existing search engine.** Project search uses
  SQLite FTS5, without another search engine or index of searchable text. Unquoted terms of at
  least two characters also match word beginnings; quoted terms/phrases retain exact token/phrase
  matching. All terms must still match one metadata or transcript document, not scattered turns.
  Names retain higher relevance weight than transcript text within R47's lifecycle groups.
  A metadata-only build advertises that limitation and retains its existing metadata substring
  matching; it never offers transcript excerpts or passage navigation.
- **R52 — Older and unavailable locations remain honest.** Existing chat/search
  data survives upgrade. For an older indexed document without passage provenance, resolve the
  location from its retained transcript only when it can be proved to describe the indexed text.
  If its source is missing, changed, incompatible or exceeds the bounded location-read budget,
  keep the result and excerpt, identify passage navigation as unavailable and offer Open chat.
  Do not silently land at another occurrence. No search triggers reindex, stops the server or
  rewrites old history; the existing offline reindex can regenerate passage locations.
- **R53 — Freshness follows persisted document boundaries.** Completed turns,
  explicitly flushed annotations and text flushed on generation close become searchable through
  the existing indexing lifecycle. An unfinished buffered turn is not promised searchable. The
  project search explains this scope and refreshes on the next query/retry; it adds no live
  transcript subscription solely to search or automatic reindex.
- **R55 — Search opens from an icon.** Supersedes R46's header field placement. The scoped
  project header offers a **Search chats** icon button, first among its quieter actions (before
  Think Tank, FS-02.R85), and ⌘K (Ctrl+K off macOS) opens the same thing anywhere on that page.
  Either opens a centered **Search chats in <project>** dialog with the field focused; results
  list inside the dialog rather than in a dropdown, with R46–R53 otherwise unchanged. Escape or
  Cancel closes the dialog and returns focus; reopening on the same page keeps the last query.
  Choosing a result closes it and opens the chat as R48 describes. The shortcut does nothing while
  another dialog is open (operator choice, 2026-12-12).

## 3. States & transitions

- **Session persistence.** A session row is written at launch and updated as the agent runs (identity,
  frozen config, rollup counts, `last_seq`, `updated_at`). It survives agent stop and server restart;
  it is the durable record the archive lists.
- **active ↔ inactive.** A session is `active` while a running row exists for its `agent_id`, else
  `inactive`. Stopping an agent flips it to inactive (still archived); resume (R11) flips it back to
  active under the same id. The archive listing derives `active` per-row from the running registry at
  query time.
- **Search-index lifecycle.** Only the current turn's searchable text is buffered. A
  completed turn or explicit non-turn flush inserts an immutable transcript document; metadata
  updates replace only the small metadata document. Restart/resume begins a new buffer and never
  reloads old transcript documents. A read-path reindex rebuilds the same document projection and
  flushes a crash-truncated final partial turn as its own document.

## 4. Edge cases & errors

- **R21.** An empty archive and empty transcript/file/command lists serialize as empty arrays, never
  `null` (guards the null-hostility class that once dead-ended the UI).
- **R22.** A malformed `limit`/`offset`/`active` query value is rejected with `422 validation` and a
  message naming the constraint, not a silent default.
- **R23.** On the untagged fallback build, an archive search never surfaces a raw `no such module:
  fts5` error to the client; the fallback (R6) is engaged instead and stale pre-search rows are
  replaced by the filtered result set.
- **R24.** A file path recorded as an absolute path under the session cwd is displayed relative to the
  cwd; paths outside the cwd are displayed as their cleaned absolute form.
- **R25.** On the FTS5 path, a non-empty `q` searches immutable documents: one current
  metadata document per session, one transcript document per completed turn, and one document for
  transcript content explicitly flushed outside a turn. Every query term must occur in the same
  document. Matching documents collapse to one result per session; the best BM25 document supplies
  rank and snippet, with metadata columns weighted above transcript content and `updated_at` then
  `agent_id` breaking ties. Existing whole-session content migrates as one immutable legacy document,
  so an upgrade does not discard previously searchable text.
- **R26.** Each FTS5 search result carries `matched_in`: `"metadata"` appears when the
  query independently matches the session's metadata document and `"transcript"` appears when it
  independently matches at least one turn, annotation, or legacy transcript document. Both may be
  present. Terms split between documents do not produce a result. The fallback path retains R6.
- **R27.** Search accepts double-quoted phrases in `q` as single terms; unquoted
  whitespace separates terms. A phrase must occur inside one indexed document. For turn-indexed
  content, a phrase cannot span completed turns or a separately flushed annotation boundary.
- **R28 — retired 2026-07-29:** The flat UI pager is superseded by R36's independent group and
  per-project agent pagers, including their reordered-boundary recovery.
- **R29.** The Archive search affordance states that all query terms must match within one indexed
  document, such as a session metadata record, transcript turn, annotation, or legacy session
  transcript (R25). The search input is programmatically associated with that scope note, so an
  empty result does not imply that the terms are absent everywhere in the session.
- **R30.** Every Archive response reports `search_mode` as `"full_text"` when the current SQLite
  connection can use the FTS5 virtual table and `"metadata"` otherwise. The UI advertises
  transcript search and the single-document scope only in `full_text` mode; in `metadata` mode its
  placeholder and scope note state that only agent/session metadata is searchable and transcript
  snippets are unavailable. Before capability hydration, the placeholder makes no transcript claim.
- **R31.** An opened archived transcript identifies the session before **Resume**: its header shows
  the recorded agent name, project, backend/model, and creation date alongside its archived,
  read-only state. The view obtains this identity from the transcript's existing
  `include_meta=true` session metadata rather than relying on live-agent state.

- **R32.** Agent archival is an explicit, reversible lifecycle action distinct from Stop.
  It requires no confirmation: a running agent is stopped first, then archived; a stopped agent is
  archived immediately. It removes only that agent from its active project dashboard, without
  changing its immutable identity, frozen session configuration, normalized transcript, search index,
  tracked files, commands, or messages. Archiving a project is a separate, warning-confirmed action:
  it stops every running agent in the project, archives every agent, and moves the project out of the
  active dashboard collection with the same preservation guarantees.

- **R33.** The Archive workspace is grouped by project, not a global flat agent list. It
  includes a project whenever the project is archived or it has at least one archived agent; beneath
  each project are its archived agents. Each project row reports its archived-agent count and whether
  that project remains active on the main dashboard. An ordinary unfiltered Archive lists only
  archived projects/agents, while R36 preserves all-session search and explicit active filtering.

- **R34.** Restore is independent per agent and per project. Restoring an archived agent
  returns only that agent to its active project's dashboard in stopped state, after which it can
  Resume under FS-01.R10. An agent under an archived project cannot be restored or resumed; the
  project must be reactivated first. Restoring an archived project returns only the project to the
  active dashboard; its agents remain archived until individually restored. An archived project
  cannot host a newly launched or running agent. A project that remains active appears in both
  collections when it contains archived agents. An archived agent's read-only transcript exposes
  **Restore**, not **Resume**; direct Resume returns `409 agent_archived`. If its project is also
  archived, project restoration is required first and the request returns `409 project_archived`.
  After agent restoration, the ordinary stopped-agent dashboard/transcript exposes Resume under R14.
  When a project definition cannot be read at all — corrupt or otherwise unreadable, as opposed to
  simply absent — Resume, Switch runtime, agent Restore, and pipeline start/control fail closed with
  an internal error rather than proceeding, because the unreadable definition may itself record the
  project archived. A missing definition remains treated as an unavailable-but-active project so its
  agents can still be worked, and agent Archive stays available for cleanup regardless.

- **R35.** The Archive workspace's empty state explains that it contains archived agents
  under their projects, while stopped agents remain on an active project's dashboard until archived.
  Project and agent search results are visibly grouped by their project, and an archived project with
  no individually restored agents remains distinguishable from an active project with archived agents.

- **R36.** Grouping replaces, rather than silently reinterprets, the flat collection contract. R1–R3,
R10, and R28 are retired and superseded by this requirement; R4's non-null `results` guarantee and
R22's `active` validation remain binding.

  `GET /api/archive` returns `{results,total,limit,offset,search_mode}`, where `results` contains
  project groups, `total` counts matching groups, and `limit`/`offset` page groups with the same
  defaults, bounds, and validation currently stated by R10/R22. Groups order by current display
  title (case-insensitive), then durable project id. With neither `q` nor `active`, it returns every
  archived project plus every project with an archived agent. With a non-empty `q` or an explicit
  `active`, it filters the complete recorded-session corpus under R6 and R25–R27 before grouping;
  this keeps active and ordinary stopped transcripts searchable even when their agents are not
  archived. A group may therefore exist only because a non-archived session matched.

  `GET /api/archive/projects/{project}` uses the same envelope, but `results` contains agent rows and
  `total`/`limit`/`offset` count and page those rows. With neither `q` nor `active`, it returns only
  archived agents; otherwise it filters all recorded sessions in that durable project. Non-search
  rows order by `updated_at` descending then `agent_id`; search rows retain R25's ranking. Every row
  reports `active` and `archived`, every group reports `project_status` and the unfiltered
  `archived_agent_count`, and both endpoints always report `search_mode`. The UI pages project groups
  and each expanded project's agents independently, resets both levels when the query/filter changes,
  labels non-archived hits by running/stopped state, and preserves retry-visible error behavior.

- **R39** — Archive also discovers Think Tank rooms under FS-21.R39, with distinct room
  identity, originating project, phase/completion reason and link to the room conversation page.
  Its "Retained room history" heading collapses the cards with the same browser preference as
  project room sections (FS-02.R71).
  Active and ended rooms remain discoverable after their project or participating agents are
  removed. Room entries are not synthetic agent sessions and do not alter the existing agent
  archive/resume contracts; opening an ended room does not automatically restart discussion.

## 5. Acceptance criteria

- **A1 — retired 2026-07-29:** Flat archive listing acceptance is superseded by A19.
- **A2** (R4, R21) — Empty archive/lists marshal as `[]`:
  `internal/archive/archive_no_fts5_test.go::TestEmptyArchiveMarshalsResultsArray`,
  `internal/server/files_commands_test.go::TestFilesEndpointEmptyList` and
  `TestCommandsEndpointEmptyList`.
- **A3 — retired 2026-07-29:** Flat archive pagination acceptance is superseded by A19; FTS5
  document matching remains covered by A11 and A19.
- **A4** (R25, R27) — Multi-term AND search semantics within one document, including no match when
  terms are split across turns:
  `internal/archive/archive_fts_test.go::TestArchiveSearchANDSemantics` and
  `TestArchiveSearchDoesNotCombineTurns`.
- **A5** (R6, R23) — Untagged build falls back to LIKE metadata search instead of erroring:
  `internal/archive/archive_no_fts5_test.go::TestSearchFallbackFiltersMetadata`.
- **A6** (R11–R13) — Resume restores frozen config and history under the same id, and rejects
  already-running/missing/unknown: `internal/server/resume_test.go::TestResumeHappyPath`,
  `TestResumeAlreadyRunning`, `TestResumeNoPersistedSession`, `TestResumeUnknownAgent`;
  `internal/server/switch_test.go::TestComposeResumeSpecCarriesFrozenLaunchConfig`.
- **A7** (R12, R14, R25, and §3 index lifecycle) — Existing immutable transcript documents survive
  restart and resume:
  `internal/index/indexer_test.go::TestResumeAfterRestartPreservesFTSContent`,
  `TestReindexPreservesFinalPartialTurn`; archived assistant stream
  fragments replay as one rendered message: `ui/src/features/archive/ArchiveAgentPage.test.tsx`.
- **A8** (R15–R18) — File/command rollups from both ACP and hook sources:
  `internal/server/files_commands_test.go::TestFilesEndpointRows`, `TestCommandsEndpointRows`,
  `TestHookCommandCapture`, `TestHookCommandCaptureMultiple`.
- **A9** (R19) — Unknown-agent tracking requests 404:
  `internal/server/files_commands_test.go::TestFilesEndpointUnknownAgent`, `TestCommandsEndpointUnknownAgent`.
- **A10 — retired 2026-07-29:** The flat Archive journey acceptance is superseded by A19 and J8.
- **A11** (R25–R27) — Indexing a later turn inserts a new transcript document without changing the
  earlier document, metadata replacement touches only the metadata document, annotations flush as
  independent documents, and archive pagination counts distinct sessions: focused regressions
  `TestTurnsAppendWithoutRewritingEarlierDocuments`, `TestReindexPreservesAnnotationFlushBoundary`,
  and `TestArchiveSearchCollapsesMatchingDocuments` under both SQLite build variants where applicable.
- **A12 — retired 2026-07-29:** Flat Archive paging acceptance is superseded by A19.
- **A13** (R25–R27, R29) — The Archive search input exposes the one-document/one-turn scope before
  and after an empty cross-turn query: `ui/src/features/archive/ArchivePage.test.tsx`.
- **A14** (R6, R23, R30) — Tagged and untagged Archive responses report their effective search
  mode, and the UI changes its placeholder and scope note without advertising unavailable
  transcript search: archive build-variant tests and `ui/src/features/archive/ArchivePage.test.tsx`.
- **A15** (R14, R31) — The archived transcript requests session metadata and renders name, project,
  backend/model, creation date, and read-only state before Resume:
  `ui/src/features/archive/ArchiveAgentPage.test.tsx`.

- **A16.** Warning-confirmed project archival stops every running agent, removes the
  project and every agent from the active dashboard, and preserves their configuration, transcript,
  search results, and tracking data across restart. A barrier regression pauses archival after its
  stop phase and proves a concurrent launch cannot register a new running row before commit. —
  `TestArchiveAgentReapsLiveOrphanBeforeCommit`, `TestArchiveProjectConfigFailureRestoresMixedAgentFlags`,
  `TestProjectArchiveReservesClaimBeforeWaitingForStart`; J5, J7, J8, J12.

- **A17.** Restoring an archived project returns only that project to the active dashboard;
  restoring an archived agent returns only that agent as stopped, with the same identity and history.
  Before restore, its transcript shows Restore instead of Resume and a direct Resume returns
  `agent_archived`; after restore it can Resume. An agent under an archived project cannot restore or
  resume until the project is reactivated and receives `project_archived`. —
  `TestAgentArchiveClaimBlocksConcurrentResume`, `TestProjectArchiveWaitsForAgentRestoreTransition`,
  lifecycle/archive route regressions; J7, J8.

- **A18.** The Archive workspace distinguishes an empty project archive from an active
  dashboard containing stopped agents, lists archived agents beneath their project rather than in a
  separate global collection, counts them, and marks a project that is still active. —
  `ArchivePage.test.tsx`, `ProjectDashboard.test.tsx`; J8.

- **A19.** The grouped API pages project groups and per-project agent rows independently,
  keeps every list non-null, and reports group-versus-agent totals unambiguously. A full-text query
  finds a transcript-only hit from a stopped, non-archived agent and renders it under a project group
  that exists only because of that match; `active` filters the same all-session corpus and both
  endpoints report `search_mode`. Open a search result and verify both browser Back and Back to Archive
  restore the query, loaded pages and scroll position, including after opening a file in the result.
  Load more agents in a group before opening an agent past the first page. It supersedes A1, A3, A10,
  and A12; A2 remains the non-null
  acceptance criterion. — `TestGroupedArchivePagesPastTwoHundredSessions`,
  `TestArchiveProjectRespondsWithActionLists`,
  `ArchivePage.test.tsx` "reaches every agent when a per-project page is reordered" and
  "loads the next result page using the rendered count as offset"; J8.

- **A20** (R37) — A tracked-file row and a diff file heading each open the
  named file in the viewer while Copy and Diff keep working, and a tracked path outside the session
  working directory or since deleted renders its stated refusal:
  `ui/src/components/chat/FilesTab.test.tsx` and
  `ui/src/components/chat/renderers/DiffBlock.test.tsx`.

- **A21** (R38) — Root and nested child file/command events roll up once under the
  parent agent across live delivery, paginated load and resume; canonical names improve
  classification, summary-only file metadata cannot create an inspectable patch, and reasoning or
  plan updates create no tracking/search entry. *Verify by* indexer/reindex fixtures containing
  duplicated pages, child session ids, background-task reconstruction and summary-only reports.


- **A22** (R39) — List active and ended rooms in Archive, open the correct room workspace,
  then remove their originating project and a participant and repeat. Verify retained readable
  attribution and room history, preserved normal session archive/resume behavior, and no automatic
  discussion restart. *Verified by:* Archive/room integration and component tests plus FS-21.A29's
  rendered retained-room discovery journey.

- **A23** (R40) — Record a command and its outcome, reload the transcript and read
  the commands endpoint and archive rollup. History, ordering and counts remain available while
  desktop and phone offer no Commands tab. *Verify:* existing tracking/server tests and focused
  chat/phone absence tests under FS-03.A61.

- **A24** (R41) — Index a turn whose tool call, tool output and edit carry unique terms beside a
  prompt and reply. Searching a prompt or reply term finds the session; searching a term found only
  in the tool call, output or edit finds nothing, while the edit and command stay tracked:
  `internal/transcript/project_test.go::TestProjectEventSearchText` and
  `internal/archive/archive_fts_test.go::TestArchiveSearchIgnoresToolActivity`.

- **A25** (R14, R42) — Opening an unknown id shows not-found with no Resume/Restore; a known
  session with an empty transcript read shows transcript-unavailable beside Resume; a failed read
  shows its message and recovers through Retry: `ui/src/features/archive/ArchiveAgentPage.test.tsx`
  ("ArchiveAgentPage unavailable transcript"); J8.

- **A26** (R43, R45) — Seed a stored session whose latest native identity and live
  effort/fast differ from its canonical metadata; interrupt a real repair process after it begins
  replacing derived data and before safe publication, then reopen and rerun. Verify preserved
  authority and a complete old or rebuilt archive/search/tracking view, and observe the existing
  Resume consumer use the retained native identity/frozen setup without a fresh conversation.
  *Verify:* isolated process/store and fake-native Resume integration; reuse existing projection,
  FTS5/fallback and continuation checks. This is wire/recovery proof, not live provider adoption.
- **A27** (R43–R45) — With populated stored snapshots, exercise an absent transcript
  root and an existing conversation whose directory or canonical log is missing/unreadable. Verify
  identity-specific failure, preserved prior snapshot/Resume data and no deletion caused by source
  absence. A genuinely empty home remains a no-op. *Verify:* focused populated-store/CLI failure
  fixtures; do not rely on the existing empty-database missing-directory test. Include a healthy
  changed transcript beside a failed source: the healthy conversation is rebuilt, the failed one's
  full prior session/search/tracking data remains usable, and the CLI returns nonzero naming the
  failed identity without printing full success. Restoring the source and rerunning completes repair.

- **A28** (R46–R47) — Seed matching running non-archived, stopped non-archived and
  archived chats, including a highly relevant archived hit and same-text hits in another project.
  Verify project isolation, one row per chat, the confirmed group ordering before pagination, and
  deterministic relevance/recency within each group. *Verify:* search-handler integration tests
  and project-search component tests, with a rendered dropdown journey at the desktop floor.
- **A29** (R48) — Open results whose displayed excerpts come from a user prompt, a
  later assistant message in the same turn, a streamed/merged assistant reply and an annotation.
  Repeat for running, stopped and archived chats with collapsed turns and after a direct-link
  reload. Verify the actual excerpt is visible and identified, no lifecycle action runs, and a new
  live reply leaves the reader at the match. *Verify:* index-to-response provenance tests and
  real-browser search-to-transcript journeys using the shared transcript renderer.
- **A30** (R48–R50) — A metadata-only hit opens normally and makes no passage claim;
  an unavailable target states the failure and offers normal opening. Type another query or switch
  projects before the prior request completes; verify stale results never win. Exercise loading,
  empty, failed/Retry, clear, keyboard selection and dismissal. *Verify:* focused component and
  handler tests plus a rendered keyboard journey. Confirm no tool-only text enters the corpus.
- **A31** (R51–R53) — Search `auth` for `authentication`, repeat with a quoted
  exact term/phrase, punctuation, accents, non-Latin text and literal query operators. Verify
  complete-term one-character behavior, same-document AND semantics, rejection of over-limit input,
  metadata-only fallback and the stated unfinished-turn limit. *Verify:* tagged/untagged real-SQL
  endpoint tests; retain the ordinary Archive's existing exact-query tests.
- **A32** (R48, R52) — Upgrade populated FTS and fallback stores without changing
  existing documents. Resolve an older hit through validated source reconstruction; preserve a
  mismatching/missing/over-budget legacy hit with an explicit unavailable state. After offline
  reindex, verify fresh provenance, the same source passage and atomic rollback of text plus
  provenance on failure. Test a later merged assistant delta, multi-event matching, repeated
  passages, attachment names, Unicode byte offsets and Markdown/code rendering. *Verify:* migration,
  index/reindex and real-HTTP locator tests with independent source-event expectations, plus A29's
  browser journey. No engine-performance or native-provider claim follows from these checks.

- **A33** (R54) — Open a running desktop chat agent: no Transcript/Files bar shows. Press
  **Files**: the viewer opens on the pinned **Files** tab listing tracked files. Open a row: its
  file tab is selected and the list tab stays first; reselect **Files**, then **Close** it, and the
  file tab is shown again. A Think Tank member or terminal agent still shows its tab bar without Files.
  *Verify:* `ChatPanel.test.tsx` and `ReaderWorkspace`/`FileTabs` component tests plus a rendered
  agent-page screenshot.

- **A35** (R56) — For an agent that touched files in its working directory, the shared folder and
  elsewhere, open **Files**: three groups show folders, not paths. Go into a joined folder, open a
  file, reselect **Files** and find the same folder; go back by trail and by Backspace with focus on
  the folder left. Search a name used in two folders and tell the results apart. Copy path and Diff
  act on the right file. *Verify:* `FilesTab.test.tsx`, `ui/src/features/explorer/tree.test.ts` and a
  rendered desktop journey on a real server.

- **A34** (R55) — On a project page, the header shows a Search chats icon and no search field.
  Clicking it or pressing ⌘K opens the dialog with the field focused; typing lists results in the
  dialog; Enter opens the selected chat. Escape or Cancel (pointer or keyboard) closes it, focus
  returns, and reopening keeps the query. Archiving the last agent or launching the first leaves an
  open dialog, its focus and query in place; another project's dialog opens empty. ⌘K does nothing
  while the New agent dialog is open. *Verify:* `ProjectChatSearch.test.tsx`,
  `ScopedProjectDashboard.test.tsx`, `ui/scripts/project-search-journey.mjs` and a rendered
  screenshot.

## 6. Deviations & open decisions

- **Project search approved direction, 2026-11-06:** keep SQLite FTS5 and add partial-word
  matching, project scope, non-archived-first/running-first priority and exact excerpt navigation.
  Bleve and a second searchable-text index were considered and declined for this change: their
  main incremental benefit was typo tolerance. Implemented 2026-11-06 through TS-02.R63–R64,
  TS-03.R82–R84 and TS-08.R156–R157. Real SQLite/HTTP, migration/repair and component tests cover
  the contracts; `project-search-journey.mjs` exercises the embedded product at 1024/1440 in all
  appearances, including exact source reveal and stable reading during fake-provider updates.
  No product decision remains open.

- **Offline reindex preservation:** the operator approved R43–R45/A26–A27's partial-repair policy
  on 2026-10-22 for CR-A1-1/2. Healthy conversations are rebuilt; failed ones retain their prior data
  and the command reports incomplete repair with a nonzero exit. This intentionally replaces the
  current removal of rows whose source is absent: missing input is not proof of deletion.
  TS-02.R56–R58's per-conversation atomic repair is implemented. Process-kill/reopen/retry and
  complete failed-projection tests live in `internal/index/reindex_preservation_test.go`;
  `TestReindexCommandPartialRepairAndRetry` proves CLI results and
  `TestFailedReindexPreservesNativeResume` proves native load without a fresh conversation.
  Independent review of CR-A1-1/2 remains due.

- R39/A22 shipped 2026-10-06 (`features/thinktank/RoomList.tsx` in `ArchivePage`); room data and
  lifecycle are owned by FS-21 and TS-14.

- **Turn documents deliberately narrow search context.** Terms and phrases do not span
  turn/annotation documents. This is the simplifying trade-off that removes whole-session rewrites;
  `ideas.md` records when evidence would justify a more complex size-bounded segmented index.
- **No-FTS5 fallback is intentionally lossy for transcript search.** The untagged build (R6) can only
  match session metadata; transcript-body search requires the `sqlite_fts5` build tag. This is shipped,
  supported behavior, not a bug — the tag is present on every real build path (`make build`,
  `install.sh`), so shipped binaries retain transcript search; the fallback protects source/dev builds
  and any runtime where the FTS5 module is unavailable.
- **Cross-document matches are intentionally absent.** Per R25–R27, a query split across
  metadata and transcript, or across two turns, returns no result instead of an empty `matched_in`.
- **Confirmed project-archive boundary.** R32–R36 preserve the complete search corpus while making
  the ordinary Archive project-grouped and archive-only. Project archival warns, stops running agents,
  and archives every agent; project and agent restoration are independent; archived agents restore
  before Resume. TS-02.R20 and TS-03.R20 own the confirmed persistence and API compatibility design.

## 7. Traceability

- **Archive/search:** `internal/archive/archive.go` (`Search`, `search`, `searchFallback`,
  `matchedIn`, `isFTS5Missing`); handler `internal/server/archive.go`.
- **Index & tracking:** `internal/index/indexer.go` (`UpsertSessionMeta`, `OnEvent`, `trackEvent`,
  `upsertFile`, `CaptureHookFile`, `CaptureHookCommand`, `bumpRollups`), `internal/index/reindex.go`;
  tracking endpoints `internal/server/files_commands.go`.
- **Streaming replay:** `internal/transcript/reader.go` (`ForEach`, shared by `ReadAll`, sequence
  recovery, and reindex).
- **Resume:** `internal/server/resume.go`, `internal/server/switch.go` (`composeResumeSpec`).
- **UI:** `ui/src/features/archive/ArchivePage.tsx` (list + search), `ArchiveAgentPage.tsx` (read-only
  transcript + Resume), `ui/src/components/chat/FilesTab.tsx`.
- **Folders (R56):** `ui/src/features/explorer/` with `FilesTab.tsx`; TS-08.R200.
- **Tracked paths as file links (R37):** `FilesTab.tsx`'s file name and
  `ui/src/components/chat/renderers/DiffBlock.tsx`'s heading call the same open-file affordance the
  transcript's own links use (FS-03.R51), so there is one path-opening path rather than three
  (`INV §2`). No tracking query, endpoint, or stored path form changes.
- **Key regression tests:** `TestSearchFallbackFiltersMetadata`, `TestArchiveSearchFTSMetadataTranscriptAndPagination`,
  `TestResumeAfterRestartPreservesFTSContent`, `TestReindexPreservesFinalPartialTurn`,
  `TestHookCommandCapture`, and `ui/src/features/archive/ArchiveAgentPage.test.tsx`.
