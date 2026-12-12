# Chuck — Implementation handoff

Settled history through v0.23.0 preparation is archived in
[HANDOFF-through-2026-11-08](../archive/state/HANDOFF-through-2026-11-08.md).
Settled review units in the v0.24.0 range are archived in
[HANDOFF-through-2026-11-16](../archive/state/HANDOFF-through-2026-11-16.md).
What v0.25.0 settled is archived in
[HANDOFF-through-2026-11-22](../archive/state/HANDOFF-through-2026-11-22.md).
What v0.26.0 settled is archived in
[HANDOFF-through-2026-11-26](../archive/state/HANDOFF-through-2026-11-26.md).
What v0.27.0 settled is archived in
[HANDOFF-through-2026-11-28](../archive/state/HANDOFF-through-2026-11-28.md).
What v0.28.0 settled is archived in
[HANDOFF-through-2026-12-03](../archive/state/HANDOFF-through-2026-12-03.md).
Use [AGENT-WORKFLOW.md](AGENT-WORKFLOW.md) for role rules; archives are not live queues.

## Current position

- **Release:** [v0.28.0](https://github.com/AsaphNoam/Chuck/releases/tag/v0.28.0) published
  on 2026-12-03 at `9ca49a5d` ([notes](../archive/state/RELEASE-v0.28.0-notes.md)), with
  ARCH-POST027-1 open under the operator exception.
  [Release CI](https://github.com/AsaphNoam/Chuck/actions/runs/47184005070) passed; the
  downloaded archive's size and SHA-256 match the manifest, and the installer is attached.
  [Main CI](https://github.com/AsaphNoam/Chuck/actions/runs/47184007186) failed on the same
  commit; see CI-QPAUSE-1.
- **Architecture:** the [post-v0.26.0 receipt](../archive/reviews/architecture/v0.26.0-next.json)
  passed the v0.27.0 gate. The §18 review of prepared v0.28.0 candidate `55f258ec` is
  complete. Its [receipt](../archive/reviews/architecture/v0.27.0-next.json) and
  [evidence](../archive/reviews/architecture/v0.27.0-next-evidence.md) record its findings.
  ARCH-POST027-2 to -8 are closed. On 2026-12-09 the operator closed ARCH-POST027-1 by accepting
  Antigravity's ordinary-approval scope (TS-04.R117); it was not fixed.
- **Architecture, next candidate:** pre-preparation review of committed `0622c467` against
  `v0.28.0`. The [receipt](../archive/reviews/architecture/v0.28.0-next.json) and
  [evidence](../archive/reviews/architecture/v0.28.0-next-evidence.md) record examined boundaries
  and findings. Route new findings through ARCH-POST028. The prepared release review and
  applicable acceptance gates remain open.
- **Verification:** Native, provider and device gates in
  [ACCEPTANCE-GATES.md](ACCEPTANCE-GATES.md) remain owed, including FS-09.A56 for Antigravity.
- **Gemini CLI research (2026-11-29):** General onboarding deferred. The
  [ACP wait-list](../ideas.md#acp-wait-list) records the v0.71.1 protocol checks, launch and
  resume gaps, and when to revisit Gemini CLI.
- **Installed runtime:** managed current is v0.27.0 (previous v0.26.0), installed 2026-11-29.
  The active dashboard runs the managed v0.27.0 `libexec/chuck` with its packaged Claude and
  Codex adapters (checked 2026-12-02). The earlier “This adapter version cannot read
  subscription quota.” report came from a source-runtime dashboard using PATH adapters, the
  expected TS-04.R109 fallback. The credentialed quota-read gate remains owed.
- **Checks:** unset CHUCK_RUNTIME_ROOT; use GOFLAGS=-p=1 and a writable isolated GOCACHE.
  Full Go suites need loopback-capable execution.
- **Public docs:** the README was rewritten for newcomers with screenshots and a tour video
  captured from the scripted demo fixture. Reference material moved to `docs/configuration.md`,
  `docs/development.md` and `docs/operator-cli.md`. The AgentDeck cutover guide and compatibility
  shims were retired 2026-11-22 (FS-10.R25, FS-13.R24, TS-08.R58).

## Active change

Native rewind Edit and cursor Fork from here: NATIVE-REWIND-1 through -4 are fixed and passed
the independent fix check. Slice 4 waits on the packaged Claude/Codex receipts and the rendered
desktop Edit journey in [ACCEPTANCE-GATES.md](ACCEPTANCE-GATES.md). CI-QPAUSE-1 needs `/investigate-bug`. The Codex
`default_mode_request_user_input` precondition and credentialed question checks remain
in [ACCEPTANCE-GATES.md](ACCEPTANCE-GATES.md).

[Follow-ups and contextual sidecars](../ready-changes/follow-ups-and-contextual-sidecars.md)
is in progress.
- **Done.** Runtime sidecar routes (TS-15): the Claude native fork, live-verified 2026-12-10;
  the same-model fresh route on both providers; fallback; and opt-in probes in
  `internal/runtime/sidecar_live_test.go`.
- **Done.** Follow-up backend (TS-16.R1–R8): migration 86, a project `follow_up_token`, the
  scoped service, a formulation worker on `RunSidecar`, the `/api/follow-ups` routes, four
  agent tools and `chuck follow-up`.
- **Done (2026-12-11).** Slice 3, desktop (TS-16.R9–R11): the file-viewer Follow-ups tab, the
  project modal, right-click capture and the Revisit composer. Revisit runs through a
  collection-scoped server receipt (migration 88, `POST/GET/DELETE /api/follow-ups/revisits`),
  which fixes FOLLOWUP-DESIGN-1 and -2. Retained collections are listed by
  `/api/follow-ups/collections`, `chuck follow-up collections` and the Archive page, which fixes
  FOLLOWUP-DESIGN-3.
- **Card alignment (2026-12-12).** Matched the Make disclosure icons, action positions,
  typography and spacing. The same-content Studio comparison in project resources
  (`followups-card-comparison/comparison.png`) uses fixture responses. Checked four
  appearances, 1024px chat, keyboard disclosure and selection clearing. Specs and embed
  passed. The full suite had one split-text assertion failure, corrected and verified
  with all 34 follow-up tests.
- **Presentation (2026-12-11).** Follow-ups now follows the Figma Make `src/follow-ups`
  composition: title/action rows, full-width descriptions, compact source chips, grouped
  project list and sectioned capture/Revisit dialogs. Capture uses the existing Radix Select
  with paged targets. Chuck semantic theme tokens remain authoritative. All 1,620 UI tests,
  spec checks, presentation checks and UI/embed build passed. Isolated fake-ACP Chromium
  captures at 1440px/1024px and all four project appearances are in project resources under
  `followups-fidelity`; these verify frontend presentation, not live-provider delivery.
- **Fixed (2026-12-11).** FOLLOWUP-REVIEW-1–9 and FOLLOWUP-DESIGN-1–3 passed the independent
  fix check, closing the sidecar post-start design review unit. Isolated Chromium and fake
  ACP recovered a settled Revisit after losing its response and restarting Chuck, with one recipient and one mail. Chromium also exercised
  an archived event locator, saved evidence for an edited file, and a later page with unchanged
  canonical counts. Capture added a source to an item beyond the first page. Evidence is under
  `follow-ups-desktop-fix` and `followup-desktop-fix-render` in project resources.
- **Acceptance (2026-12-11, `135d6695`).** FS-23.A2–A4 passed at the exercised boundaries.
  Chromium covered archived evidence and no wake, cross-project refusal, reload and generation
  recovery, concurrent edit feedback, all three Revisit destinations, and same-slug collection
  discovery. A dropped successful launch response and an injected post-launch mail failure
  each recovered to one mail for the reserved agent after restart. Signed-in Claude and Codex
  received 8,000-byte clipped payloads and read the full items. Claude received two maximum-text
  items in one send. Codex read a full item with 20 sources after all 2,000 instruction characters
  reached the recipient. Oversized refusal preserved an editable draft. All 24 focused FTS5
  state/server tests, `make check-specs` and `git diff --check` passed. The run report in shared
  project resources (`desktop-followups-acceptance/README.md`) records the fixture and evidence limits.
  FOLLOWUP-ACCEPTANCE-1/-2 are fixed and passed the independent fix check (2026-12-11). A native
  fork fenced out by a parent append or busy parent now completes the same attempt on the fresh
  route from the frozen prefix; an Edit, rewind or selection change stays stale (TS-15.R2). A
  pending tray annotation opens Follow-ups from its excerpt by pointer, context-menu key or
  Shift+F10 and is copied without being sent (FS-23.R2, TS-16.R9).
- **Acceptance rerun (2026-12-12, `759f5a40`).** The remaining rendered FS-23.A1 /
  TS-16.R12 capture gate passed in desktop Chromium against the FTS5 build with fake ACP.
  Right-click and Shift+F10 preserved the pending file annotation and copied its excerpt,
  anchor and instruction with the separate follow-up note. The parent replied during the
  native hold. Across browser reload and release, the five original captures completed
  without Retry, with one fresh-route publication for the held passage on its original
  attempt. Screenshots and the receipt are in shared project resources
  (`desktop-followups-capture-rerun-759f5a40/README.md`).
- **Done (2026-12-11).** TS-15.R3/R4: the Codex native route via the new codex-acp
  ephemeral-fork patch, plus attempt-scoped read-only retrieval (`/mcp/sidecar`,
  `search_conversation`/`read_conversation`) with an exact-name sink allow-list. Follow-up
  formulation grants retrieval on the transcript prefix at admission. Live runtime probes
  passed on both native forks, both fresh routes and retrieval on both providers (TS-15 §5).
- **Fixed (2026-12-11).** SIDECAR-RETRIEVAL-1–5 passed the independent fix check. The grant
  ends with the attempt's context and closes its own MCP sessions. Reads report sequence
  clipping. Search passages are page-bounded and the prefix fold is cancellable. The sink
  trusts only each provider's adapter-assigned tool identity. Known limits that predate the
  fix: Codex refuses parallel retrieval approvals as uncorrelated.
- **Fixed (2026-12-12).** ARCH-POST028-3/-7/-9 passed the independent fix check.
  Fresh formulation discarded a reply after a revision changed during inference. Native
  formulation discarded an already-returned reply after the revision changed during disposal.
  Ordinary parent appends still allowed fresh fallback from the original prefix. A sources-only
  capture's Retry used the original and added file snapshots with explicit per-source clipping.
  Resolve after the durable claim prevented worker registration, retrieval, and session creation.
  These checks used fake ACP and the real server and store. The installed-provider evidence
  limits are recorded in the [architecture review](../archive/reviews/architecture/v0.28.0-next-evidence.md).
- **Fixed (2026-12-12, `abb7ffcd`).** ARCH-POST028-4/-5/-6 passed the independent fix check.
  Revisit admission rechecks revisions in the receipt transaction, and the original request replays
  its receipt after later changes. Conflicts refresh the composer's revisions. Source recovery
  follows input moved by assignment handoff through the shared chat-input classifier. Capture
  keeps its chosen target and never falls back to create (TS-16.R6/R11). Evidence is fake-ACP and
  MSW only; see the [architecture review](../archive/reviews/architecture/v0.28.0-next-evidence.md).
- **Done (2026-12-11).** TS-15.R1/R5 freeze and revalidate origin provenance and use one
  folded transcript prefix for excerpts and retrieval. SIDECAR-PROVENANCE-1/2/3 are repaired
  and independently checked. Admission reads the settled revision in one SQLite snapshot,
  retained annotation quotes inherit a historical marker from their superseded transcript
  anchors, and the warm probe requires successful retrieval of a withheld checksum.
  FS-24.A2 passed through credentialed process restarts and stale completion injection on
  both providers, with fake ACP evidence for busy-parent and unavailable-native paths.
  The tightened FS-24.A1 live run passed on both providers on `6028d8d3` (Codex on its third
  run, after one search-free answer and one uncompacted parent). See [TS-15 §5](../specs/tech/TS-15-contextual-sidecars.md#5-deviations--open-decisions).
- **Fixed (2026-12-11).** SIDECAR-RESTART-SCRATCH-1 passed the independent fix check. Each
  attempt's scratch directory is `chuck-sidecar-<home tag>-*`. Before the follow-up worker
  starts, startup removes this home's tagged directories, leaving others' and symlinks alone
  (TS-15 §5). Known limits: untagged directories from before the fix need manual removal, and
  `chuck-quota-check-*`/`chuck-quota-cleanup-*` scratch still leaks on a hard crash. The live
  hard-crash recheck passed on both providers in disposable homes on `6028d8d3`. Authorized
  project-material reads remain planned.

## Decisions needing input

None.

## Resolved decisions

- Native sidecar routes (FS-24.R2), approved 2026-12-10: a new codex-acp patch exposing an
  ephemeral `thread/fork`, and Claude's `_meta.claudeCode.options` `resume`+`forkSession`
  with `persistSession:false`. Each must be verified live and fall back to the fresh
  same-model route. The operator also authorized credentialed sidecar probes and gates.

- Follow-up capture opens the interactive **Follow-ups** menu. Revisit uses the annotation
  destinations **Source agent**, **Another agent** and **New agent**. Contextual formulation
  runs once per capture or explicit retry (FS-23/FS-24).
- Keep the current HTTP error envelopes and provider model-ID ownership. Revisit each
  compatibility contract when there is a concrete caller need and a migration plan.
- Keep **Open agent** hidden after a failed launch or resume. Explain the pause and offer
  **Retry stage**, consistent with restart recovery.
- Treat an unechoed model or effort request as **Unconfirmed** where confirmation evidence is
  available. The current launch path discards that distinction before the UI sees it, so the
  display change is deferred. The operator approved using existing evidence only.

## Design consistency notes

- Sidecar post-start review (2026-12-10): FS-24's Claude provider paragraph and TS-15 §5's
  opening feasibility language predate the private Claude fork receipt later in TS-15.
  Reconcile those statements when updating the implementation specifications. This is a
  page-only note; the tool-bearing warm-parent/cache and retrieval acceptance gates remain owed.

- Annotations sidebar Figma Make refresh (2026-12-10): desktop `AnnotationTray` now uses
  source cards, an overall-instruction disclosure, segmented recipients and transcript switches.
  Styling is isolated in `annotation-drawer.css`; agent chat and room annotations keep their
  existing presentation. FS-13.R22 / TS-08.R53 updated. Verification: 141 UI test files
  passed (1583 tests, 1 skipped), style contract passed, `make embed` passed. Rendered desktop,
  recipient, overall-instruction, collapse and narrow views used an isolated Vite browser with
  stubbed API responses; no live-provider claim. Evidence lives in project resources under
  `annotations-evidence/`. Reviewed; ANN-SIDEBAR-1/-2 fixed and closed 2026-12-11.
  Follow-up: header now offers direct Discard all via a labeled trash icon. Send and
  enabled switches use the theme primary/primary-ink pair; recipient segments and draft
  count use neutral surface/text tokens. Browser verification passed across Core,
  Sky & Grove, Studio and Boring Night, including hover text and direct discard.
  Updated full suite: 1582 passed, 1 skipped, 1 failed in the untouched phone
  `AnnotationDelivery.test.tsx:165` because it expects an Annotate button on an assistant
  bubble; the current phone implementation deliberately excludes bubble rows from that button.
  Style/spec checks and embedded build passed. Theme screenshots: `annotations-evidence/theme-*.png`.

- Desktop and phone share compact, menu, reading/form, and input text sizes (TS-08.R11).
  Annotation labels and prose use the reading family, source references retain mono, and the
  shared pointer menu styles load in both entries.

- Next presentation review: decide whether crisp asymmetric technical-surface radii are deliberate
  under FS-12.R52.
- When direct-action work resumes, align TS-01.R25/TS-03.R32 with TS-04.R40 and scope FS-17
  section 6's opening sentence to the planned boundary.
- Injected-steer lifetime edge case needs `/investigate-bug` before `/fix`.
- The shared dialog entrance (`ad-dialog-enter`, `ui/src/styles/components/primitives.css`) ignores
  `prefers-reduced-motion` in every dialog, including Project Files.
- The phone agent header still repeats the model as text under the name now that the model
  switch shows it above the composer.

## Review queue

### Project state summary in the project header

- **Scope:** human-requested `/work` follow-up: the scoped project header shows the
  Projects card's agent count and shared per-state summary under the title
  (`5 agents · 1 waiting · 1 busy · 2 idle · 1 stopped`), live, over the grid's agents;
  hidden for an empty project. `CardGrid` passes it as `PageHeader` description.
  Governing requirements: new FS-02.R89/A70.
- **Checks:** `make check-specs` ok; full UI suite 1635/1635; `npm run build` ok. Rendered
  Chromium check (stubbed API) in shared resources `project-summary/`. Next owner: scoped
  review.

### Remove the project page More menu

- **Scope:** human-requested `/work`: the scoped project header no longer has **More project
  actions** or its only item, **New worktree project**; the Projects page card context menu
  keeps the worktree action. Removed `ProjectHeaderActions.more`, the header fork dialog and
  the now-unused `MoreIcon`. Governing requirements: new FS-02.R88/A69 (supersedes R60's
  header entry and R85's More menu).
- **Checks:** `make check-specs` ok; full UI suite 1629/1629; `npm run build` ok. Rendered
  Chromium check (stubbed API): header has no More, card menu keeps New worktree project;
  screenshots and script in shared resources `no-more-menu/`. Next owner: scoped review.

### Header project tabs as folder tabs

- **Scope:** human-requested redesign of the active-project tabs (option E2 of five
  mocked): every tab rests on the header's bottom line with a muted fill and a 55% accent
  strip; the selected tab drops its bottom edge into the page canvas, bolds and shows a
  full-strength strip. Hover lightens; focus draws an inset secondary outline; `+n` is a
  small outlined button. Tabs take equal shares capped at their own width, so short titles
  stay whole and long ones truncate first. CSS only in `shell.css`; no TSX, route or state
  change. Governing: FS-12.R39/R58, TS-08.R44/R77 (unchanged; treatment within them).
- **Checks:** same closure as the forest-primary unit (shared run). Rendered: working-tree
  Vite with stubbed API, seven projects with running agents, 1024 and 1440: five links plus
  `+2`, header 60px, project area ends before the connection slot, no horizontal scroll,
  no page errors; hover, focus and open overflow captured in shared resources
  `project-tabs-mocks/worktree-evidence/`. At 1024 five tabs shrink to one or two letters
  (allowed truncation). Option sheets: `project-tabs-mocks/project-tabs-*.png`.
  Next owner: scoped review.

### Core primary is forest

- **Scope:** human-requested change: Core's primary action colour moves from orange
  `#ff5a36` to forest `#315c4b`, and `--ad-action-primary-ink` from ink to panel cream so
  filled primaries (annotation Send, follow-up modal action, enabled switches) keep text
  contrast (7.2:1). Nav underline, link underline, dashboard focus outlines and the
  Appearance preview follow the token; skins and the SVG brand marks keep their own colours.
  Governing: TS-08 §3.2 core value table (updated).
- **Checks:** `make check-specs` ok; `git diff --check` ok; `tsc -b` and `vite build` ok;
  full UI suite 1630/1631, failing only the concurrent Follow-ups Retry case. `npm run
  build`/`make embed` blocked by the concurrent `followups.css` raw-font lint. Rendered:
  working-tree Vite with stubbed API (Chromium, 1024/1440), annotation Send fill
  `#315c4b` with cream text; evidence in shared resources
  `project-tabs-mocks/worktree-evidence/` and option sheets in `primary-mocks/`.
  Next owner: scoped review.

### Copy image in the file viewer

- **Scope:** human-requested `/work`: right-clicking a displayed image in any file viewer
  (chat reader, project Files, Think Tank, phone) opens the viewer menu with **Copy image**
  first, then the existing file actions. `copyImage` in `ui/src/lib/copyText.ts` shares
  copyText's availability check and Copy failed toast; non-PNG images are redrawn as PNG.
  Governing requirements: new FS-03.R138/A106.
- **Checks:** `make check-specs` ok; `FileViewer.test.tsx` 32/32; `tsc -b` and `vite build`
  ok. Full UI suite 1630/1631 and `npm run build` fail only on the concurrent Follow-ups
  Retry case and `followups.css` raw-font lint (preserved, untouched). Rendered check
  `ui/scripts/copy-image-render.mjs` (Chromium, stubbed API): PNG and JPEG both read back
  from the clipboard as 120×80 PNG; screenshots in shared resources `copy-image/`.
  Safari not exercised. Next owner: scoped review.

### Rename a group from its header

- **Scope:** human-requested `/work`: right-clicking a named group header on a scoped
  project page adds **Rename group** to the R77 menu; the dialog relabels all active
  members through new `POST /api/projects/{project}/groups/rename` (claims every member,
  rereads, one `SetAgentsGroup` transaction; phone-denied). Renaming onto an existing label
  merges, with a hint. Governing requirements: new FS-02.R87/A68, TS-03.R98.
- **Checks:** `make check-specs` ok; Go `internal/server` and `internal/state` pass in
  both variants (`make test` default run; `-tags sqlite_fts5` direct), new
  `groups_rename_test.go` also under `-race`. `make test` overall fails only on
  `TestClaudeProberUsesTheSelectedExecutable`, which also fails on clean HEAD
  (`not_logged_in`, environmental). UI: `tsc -b` ok; full suite 1629/1630, the failure
  being the concurrent Follow-ups Retry case (passes on clean HEAD). `make embed` in the
  main checkout is blocked by concurrent `followups.css` raw-font lint; a clean HEAD+change
  worktree embedded and passed a real-server browser check (`TestGroupBrowserFixture`):
  screenshots and script in shared resources `group-rename/`.
- **Integration:** concurrent Follow-ups/spec edits preserved and unstaged. Next owner:
  scoped review.

### Desktop New agent opens the launched agent

- **Scope:** human-requested `/work`: a successful dashboard **New agent** launch now
  navigates to `/agent/<id>` (`CardGrid` passes `onLaunched`); failure keeps the modal and
  its error. Governing requirement: new FS-02.R86/A67. No new visible UI.
- **Checks:** `make check-specs` ok; `npm test -- CardGrid` 45/45 (new A67 case fails
  without the fix); `tsc -b` ok. Full UI suite 1626/1627 and `npm run build` fail only in
  the concurrent uncommitted Follow-ups edits (`FollowUps.test.tsx` Retry case;
  `followups.css` raw-font lint), which were preserved, not touched. Next owner: scoped review.

### Chuck standalone product website

- **Scope** — human-requested README-based page in `website/`, revised into a conversation
  walkthrough in Chuck's light blue/white/green UI. Scrolling types composer drafts, sends
  user messages, streams replies and Think Tank turns through a verdict, selects a transcript
  sentence, composes/routes an annotation, and opens the reviewer's response. The same example
  project continues through pipelines, a live backend switch, and paired-phone permission.
  All README capabilities and installation/update/privacy guidance remain covered. This is a
  standalone static site; the dashboard and application contracts are unchanged.
- **Verification** — `make check-specs`, `node --check website/app.js`, and `git diff --check`
  passed. Chromium asserted draft/sent/streamed states, sequential debate/judge, annotation
  selection/input/recipient/send/reviewer states, backend menu/continuation, phone approval,
  chapter/Next controls, reduced motion, full transcript, copying and overflow at 1440×1000,
  1024×768, 390×844 and 320×568; no page errors. Independent rendered critique inspected desktop
  and phone views. Shared resources retain `conversation-*.png`,
  `conversation-website-check.cjs`, `conversation-website-results.json`, and the browser
  recording `chuck-conversation-walkthrough.mp4`.
- **Delivery** — local static source only; hosting was not selected. Run instructions are
  in `website/README.md`. The UI is labeled a recreated walkthrough with an example project.
  Show complete steps, reduced-motion preferences, a linear transcript, and keyboard step
  controls provide alternatives to scroll animation. Unused screenshot copies were removed.
- **Presentation follow-up** — new bubbles fade in once over 240 ms, retaining their arrival
  time through streaming updates. Reduced motion and complete steps show them immediately.
  Progress now resets for each narrated moment and sits below its caption in the text column.
  Chromium verified fade continuity, static history, moment reset and placement, and reduced
  motion at 1440×1000, 390×844 and 320×568. Shared evidence:
  `website-arrival-progress-check.cjs`, `website-arrival-progress-results.json`, and
  `moment-progress-*.png`.

## Confirmed investigations

### PHONE-MARKDOWN-OVERFLOW-1 — repaired phone Markdown scrolling (2026-12-09)

Android Chrome showed the table and its following prose panning together. The phone's implicit
annotation grid column grew to fit wide Markdown, and the transcript row scrolled around the
entire message. The grid column now fits the row, and assistant Markdown uses its own scroll
frames (FS-03.R79, TS-08.R108, INV §§13/17).

`node scripts/phone-render.mjs '' <screenshot> --markdown-overflow-check` reproduced the
overflow before repair and passed afterward at 320px and 390px in Chromium. It verified local
table and code scrolling, stationary prose, and a Mermaid diagram fitting its frame. The
paired Android swipe remains unverified.

### PHONE-SCREENSHOT-LINK-1 — local screenshot links refused on phone (2026-12-05)

**Report:** “that file is not tracked by this agent” in the phone's full-screen reader after
tapping the screenshot links for `509a16d3`. Phone build unverified. The relevant routes are
the same at v0.28.0 and at the investigated source revision.

**Confirmed:** Both PNGs exist in the project resource directory. The live local `tracked_files`
index has zero rows for either absolute screenshot path or resolved path. The phone transcript
passes an unmatched path to the reader, and the paired route returns `404 remote_file_not_tracked`
before reading the file. Inline local Markdown images use `/image`, which applies the same filter.
This matched FS-20.R56 and TS-13.R22 at the time of the report. FS-20.R65 now covers the
same-project links that were refused. See the project shared-resource review unit above.

**Evidence:** Read-only query against the local state database, PNG signature checks, and
`TestRemoteTrackedFileRead` against the paired route fixture. The reported phone error is
visible in the operator's screenshot.

## Investigations awaiting evidence

### SKILL-PICK-DUPLICATE-1 — leading letter doubles after a blue skill pick (2026-12-04)

**Report (verbatim):** “using the skills dropdown autocomplete sometimes has a weird bug where
after it replaces the text with the blue text it duplicates the first letter so for / work it
does wwork after you hit space and type something else”. **Clarified sequence:** start with an
empty draft, type `/work` in full, click the suggestion, type `after` using the inserted space,
then press Space. The 2026-12-05 screenshot confirms the phone agent composer on Android,
with a Codex session and the software keyboard open. The draft reads `wwork after wwork after`
in plain text. The attached recording identifies Chrome. The device keyboard version and input
trace remain unknown. The local managed install points to v0.28.0. The `ui` source at `50ad4a1e`
matches that tag.

**Initial controls.** FS-03.R121/A96 and TS-08.R177/R180 require accepted names to preserve
surrounding input and their invocation. On macOS 15.7.7, the rendered app passed 102 runs in
Chromium 153 with stubbed APIs. The desktop agent page, expanded dashboard, and emulated phone
kept a single `work` in the textarea and paint layer and `/$work` in the saved draft after accepting
`/w` or `/work`, pressing Space, and continuing to type. Covered click/tap, Tab and Enter, with
and without a pause after acceptance. A desktop Chromium composition probe also passed. Space
while the dropdown is still open inserts whitespace and closes it.

**Exact-sequence follow-up.** On the same UI source, 144/144 browser runs passed in installed
Chrome 158 and Playwright WebKit 26.6 with stubbed Claude `work` and Codex `$work` command
entries. Across all four appearances, the desktop agent page, expanded dashboard and emulated
phone preserved a single blue `work`, textarea `work after `, caret at 11, and the exact provider
invocation in the saved draft. Keystrokes were browser-automated. Native Safari automation was
disabled, and physical keyboard and phone input remain unverified. The shared traces and
`exact-probe.mjs` record the sequence and observations.

**Android follow-up.** Chrome 158 with a Pixel profile and DevTools composition events
preserved `/$work after ` whether `/work` itself was composed or typed normally. During a
reported composition the picker closed, and it reopened at commit. A deliberately forced native
replacement of picked `work` with `wwork` yielded plain `wwork after ` and saved the same text.
This control confirms that an edit overlapping the pick removes its formatting. The device's
unsolicited edit remains unreproduced. `android-ime-probe.json` and `android-ime-probe.mjs` hold
the controlled traces.

**Confirmed on-device reproduction, probable cause.** `Screen_Recording_20261205_122247_Chrome.mp4`
shows blue `work` and plain `after` until about 5.7 seconds. The keyboard simultaneously shows
`workafter` and suggests `work after`. On the final Space, at about 5.8 seconds, the draft changes
to plain `wwork after` and the keyboard shows an undo icon. The keyboard likely retained the
word it began after the slash despite Chuck's replacement of `/work` by `work ` at the same caret
offset. The displayed `workafter` is nine characters and the draft `work after` is ten. Replacing
the last nine with `work after ` leaves the original `w`. Chromium describes Gboard's correction
as a deletion followed by a commit in its [Android IME adapter](https://chromium.googlesource.com/chromium/src/+/refs/heads/main/content/public/android/java/src/org/chromium/content/browser/input/ImeAdapterImpl.java).
A Pixel-profile Chrome replay using that inferred deletion and the keyboard's displayed
correction produced plain `wwork after ` and saved it without the invocation. Both a normal Space
and a replacement limited to `after` retained the blue pick and `/$work after `. The replay models
the suspected input range. An actual device input trace is still needed to establish the range
and event order. The cropped frame sequence and `android-keyboard-correction-replay` script and
trace are in `skill-space-investigation/`.

**Distinguishing check.** Capture one on-device reproduction from the suggestion tap through the
final Space. Record
`compositionstart/update/end`, `beforeinput/input` types and data, and the textarea value and
selection on both sides of the first unexpected edit. This isolates whether the keyboard delivers
a replacement over the skill, or the app introduces text after intake. A separate confirmed
paint conflict is in Review findings. Traces are in `skill-space-investigation/`.

### MAC-MEMORY-1 — two resets during Ungrouped verification (2026-11-29)

**Confirmed:** macOS Jetsam snapshots at 22:37:43/22:39:41 show compressor-space exhaustion,
with Node as the largest process; two button-reset records appear at 22:41:57/22:50:26.
Agent `a_1ede5d` repeatedly overlapped full UI tests with `make embed`/`npm ci`, producing
missing-package and worker-exit errors, then retried heavy verification. **Probable:** this
verification load contributed alongside existing Chrome memory use. **Undetermined:** largest
Node PID ownership, implicated Chrome tabs, and the second reset's precise memory state.
No retained argv/PPID or second memory snapshot establishes a product-runtime leak.

Evidence and analysis: shared project resources
`memory-incident-2026-11-29/REPORT.md`, original Jetsam/reset reports and bounded logs.
No browser/test reproduction attempted, no product/spec edits. Next verification owner must
serialize install/build/tests, confirm prior workers exited, and capture process ownership and
memory under a capped test run. **Worth fixing:** verification resource budgeting and the
test/install race; no numeric UI-worker memory budget is specified today (TS-06.R4/R5,
INV §4/§16). **Fix model:** medium — Codex Sol 6.1/6.2 or Claude Opus 5.5.

### MIDTURN-SEND — regular message appeared delivered without a pending tail (2026-11-24)

The ANNOTATION-QUEUE report also described a regular mid-turn message appearing as a notification
and then an ordinary transcript row without Withdraw. No affected agent, time, clicked action,
notification wording or installed version was supplied. Fresh Send still queues behind an active
turn; explicit Steer and Send received after turn completion deliver immediately. Cause remains
undetermined, with no established code defect. Correlate the incident before selecting a fix;
the separately reproduced annotation queue-display defect is closed.

### TAB-BLANK — Chrome shows only the theme background on tab return (2026-11-17)

Cause undetermined; native Chrome painting is unverified. Its findings were fixed: desktop browser
failures and a lost shell on foreground return now log `browser diagnostic` records
(TS-03.R92), and settled Markdown is no longer re-parsed on each streamed update (jsdom, 900
messages: ~300 ms to ~8 ms per update). The synthetic Chrome long-task fixture was not rerun;
the event projection and row render still run over the whole history per delta. Next evidence
from the next incident: those `dashboard.log` records for the time, plus a screenshot taken before
clicking. No records with the shell present points to a paint problem; the CSS comparison of
`ui/src/styles/base.css:16–26` is then the next step.

### EFFORT-BUDGET — worker infers a work budget from its own configuration (2026-11-05)

**Report (verbatim):** “agents in a pipeline read the implementation manifest, saw their reasoning
was set to low, and decided to self limit on an imaginary budget, which made them fail the task
because 'the budget ran out'”. No run/agent identity, timestamp, manifest path, version or logs
were supplied. Investigated source at `47268443` on macOS and read-only local Chuck state and
recorded conversations. No matching incident was identified; the report's “implementation
manifest” must not be assumed to mean Chuck's runtime `ExecutionManifest`.
**Clarification (verbatim):** “The worker one the one that saw its own config and made up it's
own additional budget”. The reported initial failure is the worker's self-imposed constraint;
coordinator acceptance and subsequent recovery exhaustion have not been established.

**Expected behavior / classification:** FS-14.R97–R99 authorizes the work needed to meet the goal,
requires the owner to evaluate failed/blocked child evidence, and reserves human attention for
a real unavailable decision, permission, checkpoint or exhausted operation. FS-18.R15/R21 and
TS-11.R24 define runtime facts and requested-delivery metadata; TS-09.R68 explicitly leaves
semantic completion judgment with the owner. Low effort does not change those obligations.
The reported premature stop would violate that completion contract. **Diagnosis: undetermined.**
The absence of an explicit warning against this particular inference does not establish a prompt
defect or justify adding standing context. The earlier probable guidance finding, mandatory fix
classification and model recommendation are withdrawn. No code defect, specification gap or
missing diagnostic at the actual failure point has been demonstrated from the available evidence.

**Evidence and limits:** no effort-to-work-budget conversion was found in the inspected source.
Actual recovery is `pipeline.recovery.used/limit`, default three
(`internal/state/pipeline_decisions.go:27,229–244`), charged on repeat/backward/recovery
transitions (`internal/pipeline/decisions.go:67–87`), independently of effort or report prose.
`internal/state/pipeline_tasks.go:317–388` validates report authority/structure, as specified;
acceptance does not certify the truth of a claimed blocker. The existing
`TestRecoveryExhaustionPausesAndResumeRenewsTheAllowance` and
`TestQuestionPausesAndTheAnswerContinuesTheRun` pass (focused `go test ./internal/pipeline`,
2026-11-05). They verify genuine recovery/pause mechanics, not the reported model behavior.
No behavioral reproduction or skipped regression is claimed. Next evidence needed is the affected
worker's exact assignment, config/manifest tool result, and recorded explanation/report of the
stop. Inspect those before choosing a remedy; determine whether an instruction, misleading
metadata presentation, actual provider limit, or unsupported model inference supplied the alleged
budget. Any proposed change needs a bounded comparison with independently checkable completion
evidence; prompt delivery alone cannot establish improvement. History separates manifest recording
(`90f27319`, expanded `0f89e683`) from goal-led
recovery (`fb410fdb`); it does not establish when the reported inference began. No product code,
specs, live user state or unrelated dirty files changed.

## Review findings

### Project Follow-ups: existing items by origin, project-wide attribution — **Fix model:** medium — Codex Sol 6.1/6.2 or Claude Opus 5.5.

Reviewed `999dab72` on `cb8313c2` with the subsequent Follow-ups presentation changes from
`4caf945e`. Requirements are FS-23.R1/R2/R3/R5/A5 and TS-16.R1/R5/R9/R10. The next owner
is `/fix` on this unit, followed by the independent fix check.

- **Must fix** **PROJECT-FU-1** — A selected chat can become ineligible while the form is open.
  Stop the selected chat in another window. It disappears from the attribution options, but the
  browser displays **Entire project** and Create still posts the stopped chat's ID. The server
  accepts it. The group form also remains submittable when its New follow-up button disappears.
  Revalidate the selected origin while preserving input, and enforce project-form eligibility at
  submission without narrowing direct chat capture. Verify a stopped selection cannot save
  under either attribution until the operator explicitly chooses an eligible one
  (`ProjectFollowUpsDialog.tsx:23–26`, `FollowUpsPanel.tsx:150–154,324–351`,
  `internal/server/follow_ups.go:334–353`; FS-23.R2/A5, TS-16.R9, INV §§1/8/19).
- **Must fix** **PROJECT-FU-2** — A replacement project offers running chats retained from the
  previous project with the same slug. Force-remove a project definition with a running chat,
  recreate its slug, then choose that chat in the replacement project's modal. Create returns
  201 and closes the form, but the item was written to the old collection and the replacement
  still shows zero. Use retained collection identity for the roster and validate it at create
  admission. Verify replacement and retained collections before and after a refused stale save
  (`ProjectFollowUpsDialog.tsx:23–26`, `FollowUpsPanel.tsx:333–335`,
  `internal/server/follow_ups.go:136–144,334–339`; FS-23.R2/R3/R6, TS-16.R1/R9, INV §§8/11/19).
- **Must fix** **PROJECT-FU-3** — Resolving a group's last open item destroys that group's
  unfinished New follow-up form. Type a title, resolve the last item in the same modal, then
  reopen it. The form reappears blank. Keep draft ownership independent of the list projection.
  Verify text survives the group's disappearance and remains available to save or cancel
  (`FollowUpsPanel.tsx:97–113,141–154`; FS-23.R3, TS-16.R9, INV §§1/8).
- **Worth fixing** **PROJECT-FU-4** — A project-only Revisit says **1 origin chat** even though
  Source agent is disabled for lack of an origin. Count actual chat IDs for the summary and
  keep the project-only and mixed recipient rules. Verify project-only and mixed selections
  (`FollowUpRevisitDialog.tsx:76–84,195–202`; FS-23.R5, TS-16.R10, INV §8).

PASS focused Go Follow-up and CLI tests with `sqlite_fts5`, and `FollowUps.test.tsx` (21 tests).
Chromium at 1440 and 1024 px with an isolated Chuck server and fake ACP verified existing-item
grouping, stopped chat exclusion at initial open, title-only project capture, and Source agent
refusal in the composer. HTTP Revisit to Another agent and New agent delivered with fake ACP.
The four scenarios above failed. The component test uses a static roster, so eligibility changes
while the form is open require separate coverage. Replay and rendered evidence are in shared
resources `project-follow-ups-review-999dab72/`. Live-provider delivery remains unverified.

### ARCH-POST028 — combined review of `0622c467` after `v0.28.0` — **Fix model:** difficult — Codex Sol 6.1/6.2 or Claude Opus 5.5.

- **Must fix** **ARCH-POST028-8** — Retained chat navigation asserts a match on the first
  sequence alone, before validating the saved source or its range
  (`ui/src/features/followUps/useFollowUpSource.tsx:14–28`). The store also lacks the specified
  revision and qualified file identity (`internal/state/follow_ups.go:34–46`). Use shared
  source identity checks at the navigation boundary. Retain a multi-event passage and remove
  part of its range while keeping the first event. Require the saved-evidence fallback in
  both live and archived views (FS-23.R4, TS-16.R3, INV §§2/8/23).
- **Must fix** **ARCH-POST028-10** — Phone history windows are cached per live tick for five
  minutes, outside the budget applied to the visible windows
  (`ui/src/remote/AgentScreen.tsx:775`, `connection.ts:96–108`, `main.tsx:9–11`).
  Six successful near-limit results retained 12,252,471 encoded bytes on the query cache alone.
  The candidate doubles each window and also holds read-ahead and live-bridge state. Use bounded
  ownership across live, older and retained cache data. Cancel or serialize a superseded older
  read so recovery and navigation do not leave concurrent requests
  (`AgentScreen.tsx:755–765,906,1067`, `ui/src/api/client.ts:134–138`).
  A deferred old-revision read and a new-revision read overlapped in the isolated component probe.
  Verify retained bytes and request count during sustained traffic and revision changes
  (FS-20.R13, TS-13.R18, INV §§1/16).
- **Must fix** **ARCH-POST028-11** — The new fork affordance owner materializes every active
  turn cursor on each windowed read and again on each live turn end
  (`internal/server/sessions.go:757–775`, `fork_point.go:139–190`,
  `internal/state/turn_cursors.go:60–76`). The read count per single event grows with the
  entire chat, making cumulative cursor work quadratic over completed turns. The phone does
  not expose these actions. Keep affordance policy centralized and look up only the cursors
  required by the emitted events. Verify row reads and allocations on a long chat across live
  publication and an older phone page (FS-20.R13, TS-04.R129, INV §§2/16).
- **Worth fixing** **ARCH-POST028-12** — A queue release or assignment transfer before the
  phone's first successful positive poll can leave a permanent “Queued” notice
  (`ui/src/remote/AgentScreen.tsx:834–848`, `internal/state/attachment_receipts.go:217–274`).
  Absence only clears the notice after an earlier positive poll, and the original conversation
  may receive no matching delivery event. The isolated component probe showed the stale
  “Queued” notice beside the released input. Verify immediate release and transfer before the
  first post-acceptance GET, including a delayed pre-acceptance response (TS-09.R69–R71,
  INV §§19/20).
- **Worth fixing** **ARCH-POST028-13** — The formulation loop serially waits for every due
  historical provider cleanup before admitting pending generation
  (`internal/server/follow_ups.go:475–490,508–536`, `internal/state/sidecar_cleanups.go:37–43`).
  Broken disposal can monopolize the loop while formulation slots are free. Separate the
  schedules and bound cleanup batches. Verify that a new capture starts while multiple cleanup
  operations time out (TS-15.R8, TS-16.R7, INV §§16/18).
- **Must fix** **ARCH-POST028-14** — Fresh Codex sessions use different instruction delivery
  depending on which driver entry point creates them. Start selects verified additive
  `systemPrompt` delivery, while Resume can also call `session/new` and still writes Chuck text
  into `CODEX_CONFIG` (`internal/runtime/chat.go:500,589–594,2061`). Cross-backend Switch and
  fresh-context Edit reach this branch (`internal/server/switch.go:240–260,509–514`,
  `edit.go:596–605`). The managed fake-ACP probe saw no additive append on the fresh Resume
  wire. Share the purpose-based choice and prove additive instructions and missing-advertisement
  refusal from all fresh purposes, preserving legacy loaded-session behavior (TS-04.R121, INV §§2/24).
- **Worth fixing** **ARCH-POST028-15** — The composing flag outlives the phone textarea that
  owns it (`ui/src/remote/AgentScreen.tsx:603,620–621,654,679,1409–1421`). A component probe
  composed text, switched to Files, returned and typed a skill prefix. The draft changed and
  the picker stayed closed. Clear the input-scoped flag on replacement or unmount, and verify
  normal picks after switching panes and after Stop/Resume. Keep physical keyboard acceptance
  with SKILL-PICK-IME-1 (FS-20.R58, TS-08.R180, INV §§1/13).
- **Worth fixing** **ARCH-POST028-16** — Consolidating through thoughts exposes a latent mail
  attribution bug in the shared desktop/phone projection. A standalone mail record, a thought
  and a later matching tool call form one run. The reducer assigns mail to that future call
  (`ui/src/components/chat/toolRun.tsx:36–38,46–74`). The isolated projection probe verified
  that the standalone record disappears and the later call gains its details. Require the
  owner to have started before the record, and retain ambiguous mail chronologically
  (TS-08.R161/R184, INV §§8/20).
- **Worth fixing** **ARCH-POST028-17** — Follow-up list reads hydrate every source for every
  item, source limits apply per mutation, and the desktop polls every loaded page while
  generation is pending (`internal/state/follow_ups.go:413–415,430–476`,
  `internal/server/follow_ups.go:276–279`, `ui/src/api/followUps.ts:146–154`). Page size
  does not bound the evidence carried by a list or the work repeated by polling. Use a shared
  bounded list projection and read exact evidence from detail. Verify payload size and
  request cost after repeated source appends and multiple loaded pages (TS-16.R4, INV §16).
- **Worth fixing** **ARCH-POST028-18** — Run detail uses a regexp over persisted English
  attention text to reconstruct the synthesis-size refusal and limit
  (`ui/src/features/pipelines/RunBrowser.tsx:122–131`,
  `internal/state/pipeline_tasks.go:660–664`, `internal/pipeline/rooms.go:132`). The
  component fixture independently spells the same prose. Make the run projection authoritative
  for the reason and numeric limit. Exercise the real output refusal through its HTTP
  projection, including a legacy paused row and a different failure (FS-14.R86/A52, INV §§2/17/20).
- **Must fix** **ARCH-POST028-19** — The paired tracked-text route checks resource ownership
  using a resolved ancestor, then independently opens the original path
  (`internal/server/remote_routes.go:595–614`, `fileread.go:117–131,221–262`). The open
  rejects final-component symlinks but does not bind the opened file to the previously
  classified parent. Use the same directory authority for classification and read, as on the
  shared-resource path. Verify that an ancestor change between classification and open
  cannot cross the project boundary (FS-20.R65, TS-13.R22, TS-05.R30, INV §§5/14).
- **Must fix** **ARCH-POST028-20** — Resume can start a different interface and persist it
  before reading back an unresolved chat rewind (`internal/server/resume.go:215–243,319–365`,
  `lifecycle_start.go:70–78`). A successful terminal start cannot prove the chat history. It
  is stopped on the read-back failure after the agent's default Resume identity has changed.
  Require chat recovery while a rewind is open. Exercise a stopped unresolved edit with a
  terminal override and verify zero terminal launch, unchanged identity and successful
  ordinary chat read-back (TS-04.R127, INV §§1/15/24).
- **Must fix** **ARCH-POST028-21** — The isolated runtime deadline does not cover writes to
  adapter stdin. `Transport.Call` sends synchronously before selecting on cancellation, and
  `Notify` has the same writer (`internal/runtime/transport.go:206–270`). A stalled adapter
  can block a sidecar with a full pipe before it reaches timeout handling, and can also block
  cancellation/disposal. Two stuck attempts can consume the host's formulation slots. Verify
  a non-reading fake adapter after setup. Require bounded attempt failure, owned process
  disposal and capacity recovery (TS-15.R6–R9, INV §§4/16/18).

### SKILL-PICK-DUPLICATE-1 — Android phone skill picker investigation — **Fix model:** medium — Codex Sol 6.1/6.2 or Claude Opus 5.5.

- **Must fix** **SKILL-PICK-IME-1** — The Android Chrome recording reproduces text corruption
  and loss of the selected command on the final Space after `/work` → tap Work → type `after`.
  `AgentScreen.tsx` replaces the focused textarea's token and sets the caret without changing the
  offset in this case. The Android keyboard appears to retain the original word and then applies
  a correction over the selected command. See the probable mechanism and modeled input above.
  Validate a phone acceptance path that updates the keyboard's editing context while preserving
  focus, normal text correction, and the exact command invocation. The distinguishing acceptance
  case is this sequence on Android Chrome with the software keyboard open, including one normal
  text correction after the inserted separator (FS-20.R58/A29, TS-08.R177/R180, INV §§13/17).
  The Android acceptance path now focuses a fresh textarea with the committed value and caret.
  Chromium with a Pixel profile verifies node replacement, focus, caret, the retained blue name,
  and canonical saved draft. Independent fix review found no material defects. Physical Android
  keyboard verification remains open in [ACCEPTANCE-GATES.md](ACCEPTANCE-GATES.md).

  **SKILL-PICK-PAINT-1 repaired.** The active-pick selector now overrides the phone's default
  textarea color. The rendered phone matrix verifies transparent native text under the blue layer
  at 360, 390 and 430px (TS-08.R180, INV §§13/17). The rendered suite went from 41/45 to 45/45.

### CI-QPAUSE-1 — hosted CI fails the question-pause continuation test (2026-12-03) — **Fix model:** difficult — Codex Sol 6.1/6.2 or Claude Opus 5.5.

- **Must fix** **CI-QPAUSE-1** — On `9ca49a5d` (v0.28.0), hosted
  [main CI](https://github.com/AsaphNoam/Chuck/actions/runs/47184007186) failed
  `TestConversationAnswerContinuesQuestionPause` in `internal/server` on both attempts. Both the
  `prompt` and `annotations` subtests fail at `goal_led_input_test.go:181` with “provider prompts
  = 2, want 1”, so the continued visit may reach the provider twice. The test passed in local
  `make test` on `827262f2`, 20/20 locally and 10/10 under `-race` on the v0.28.0 tree. Release CI
  does not run this package's test. The cause is undetermined; diagnose it with
  `/investigate-bug` before `/fix`. Candidate classes: a duplicate dispatch race or a
  test-oracle timing defect (INV §§5/17/19). A passing rerun cannot close it (completion checks).

## Blocked on human

The published `v0.11.0` release body remains empty; its notes are in
[`RELEASE-v0.11.0-notes.md`](../archive/state/RELEASE-v0.11.0-notes.md).
Editing that older release is separate publication work.

## Release record

Latest published version: [v0.28.0](https://github.com/AsaphNoam/Chuck/releases/tag/v0.28.0),
tag `v0.28.0` (annotated, `Release v0.28.0`) at `9ca49a5d`. It was pushed with main
(`22d7dc88..9ca49a5d`, 83 commits) on 2026-12-03. `6222231c` refreshed the generated embed
index. Its independently verified coverage is recorded in the receipt (`9ca49a5d`). The release
page body is empty, as for v0.27.0; the notes live in the repository. The installed app was not
changed.
