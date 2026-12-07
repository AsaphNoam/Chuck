# Usability review run — 2026-12-07

## Scope and outcome

- **Scope:** an end-to-end pass weighted toward what changed since the
  [2026-11-21 run](usability-review-run-2026-11-21.md) (`10d01e1b..81db4f30`, 192 commits). Covered:
  first run and first chat, chat surfaces, questions, file links, the composer, annotation,
  Ungrouped actions, Tasks, backends, the phone, restart durability and the CLI.
- **Baseline:** `81db4f30` on `main`, built in a detached worktree (`/tmp/chuck-ur-2026-12-07/src`)
  with `make dist`, plus an untagged build, a `-tags "sqlite_fts5 dev"` build (fake tailnet) and
  fakeacp. Uncommitted phone-icon edits in the main tree were not part of the build.
- **Outcome:** no BLOCKER. Two MAJOR and four MINOR findings, plus one POLISH, all confirmed in the
  running product. Five parallel journey batches were stopped before they reported. Their
  screenshots survived but their observations did not. The main reviewer then drove the scope below
  directly, and the coverage is narrower than a full J1–J23 matrix.
- **Prior findings now fixed:** added (`+`) diff lines can be annotated; bare `name:line` links
  open; task Delete confirms (`Delete…`); the OpenHands backend is gone.

## Setup

- **Fixtures:** `fresh` (`M-fresh`, :4561); `seeded` (`M`, :4560: project `demo` on a scratch Git
  repo with two skills and shared files, including one with a space, and 14 fake agents across
  `numbered_turns`, `stream_text` with file links, `thought_stream`, `subagent_flow`,
  `diagram_stream`, `tool_flow`, `permission`, `question` and `activity_showcase`); and the phone
  home left by batch E (:4550, fake tailnet :4551, paired Android profile).
- **Browser:** Playwright Chromium 1440×900. Phone: Pixel 7 profile at 390px.
- **Repo changes:** none to product code or specifications.

## Journey results

| Journey | Result | Coverage | Evidence |
|---|---|---|---|
| J1 First paint | PASS | Fresh home: no console errors, styled shell (Instrument Sans, themed background), no seeded project. | [open](usability-review-2026-12-07-evidence/M-J2-1-open.png) |
| J2 First chat | FAIL | Independent readiness (Codex ready while Claude checking), Start chat with an absolute folder → chat opens, `onboarding_complete` and default project saved. Relative folder → orphan project (finding 1). Real-provider branches SKIPPED (no credentials). | [relative](usability-review-2026-12-07-evidence/M-J2-2-relative.png) |
| J3 Chat | PASS with finding | Streaming, live Thinking collapses independently and finished turns fold into Show activity, file links (line mark, Markdown, CSV table, binary refusal, outside-root per R64, missing), shared-file `@` (heading, query, blue pick, viewer open), skill rows (readable names, blue pick, `/code-review` delivered), paperclip Attach. Encoded-space link fails (finding 2). Diagrams, Edit/Fork, queue and steer not re-driven. | [viewer](usability-review-2026-12-07-evidence/M-J3comp-5-viewer.png) |
| J4 Questions | PASS | Desktop card with countdown, automatic **Skipped — no answer in 5 minutes**, answer with secret → **Hidden**, secret absent from page, logs and home, fake received the value, reload keeps fields live (values cleared), **Cancelled** after server restart. Permission prompts are not shown by default because seeded `skip_permissions` is true; not re-driven. | [answered](usability-review-2026-12-07-evidence/M-J4q-3-answered.png) |
| J5 Grid / Ungrouped | PASS with finding | Stop group and Archive group dialogs (scope wording, Escape cancels), header More menu, Grid layout popover and focus return. Group summary copy (finding 3). | [stop group](usability-review-2026-12-07-evidence/M-J5grp-Stop_group.png) |
| J9 Backends | PASS | Add backend lists Claude, Codex/OpenAI, OpenCode and Antigravity (no OpenHands). Antigravity note says to run `agy` to sign in first. | [antigravity](usability-review-2026-12-07-evidence/M-J9-antigravity.png) |
| J12 Restart | PASS with finding | Layout file byte-identical, running task → `interrupted` with project banner "1 task needs attention", pending question → Cancelled. Agents stop on SIGTERM restart. Resend offer (finding 4). | [restart](usability-review-2026-12-07-evidence/M-restart-1.png) |
| J13 Annotate | PASS (partial) | Files → Diff, gutter click on old-side removed and new-side added lines offers **Annotate lines 1–1**. Delivery not re-driven. | [added](usability-review-2026-12-07-evidence/M-J13-10-added-new-gutter.png) |
| J15 Tasks | PASS | Reading layout, expand detail (Cancel, `Delete…`, Record result), native validation on empty submit, CLI-created tasks appear. | [detail](usability-review-2026-12-07-evidence/M-J15-3-detail.png) |
| J16 Canvas | PASS | Right-click on edge, corner and centre canvas → New project. | [canvas](usability-review-2026-12-07-evidence/M-J16-canvas.png) |
| J20 Phone | PASS with finding | Home Needs you for a question, phone answer, skill suggestions with readable names, quota disclosure (5-hour/Weekly left, local reset times), Stop dialog (Stop / Stop and archive), Resume at the bottom of the stopped chat, then resumed. Pull-up refresh BLOCKED (CDP touch emulation inconclusive). Full-screen reader not reached (no assistant file link in that fixture). Copy (finding 3). | [stopped](usability-review-2026-12-07-evidence/M-J20-11-stopped.png) |
| J21 CLI | PASS with finding | No dashboard → exit 3 with guidance; unknown agent/task → exit 1; missing input or stray argument → exit 2 with a readable message; task create (agent target) and refusal of a bad `target_kind`. Help listing (finding 5). |  — |
| J6, J7, J8, J10, J11, J14, J17, J18, J19, J22 (desktop states), J23 | NOT RE-RUN | Batch screenshots exist under `/tmp/chuck-ur-2026-12-07/evidence/` but their step results were lost. The proposal-card change `81db4f30` and Customize runtimes `d5b1cab6` are unexercised here. | — |

## Findings

### Must fix

1. **UR1207-FIRSTCHAT-1 (MAJOR)** — A bad folder in the first-chat form creates a broken project
   and a retry leaves it behind (FS-04.R64; INV §§8/19). Fresh home → type `relative/dir` → Start
   chat. Chuck creates project `dir` (`cwd: "relative/dir"`) and locks the folder field and Start
   chat. Its only route on is "Repair its folder in Settings". After a reload the form is blank and
   does not list `dir`. Entering the right folder creates a second project and opens the chat. The
   broken `dir` project stays on the projects canvas. Expected: refuse an unusable folder before
   creating anything, or keep the created project as the resumable step across reload. Reproduced
   once end to end. The project list and config were checked on disk. Evidence:
   [relative](usability-review-2026-12-07-evidence/M-J2-2-relative.png),
   [orphan](usability-review-2026-12-07-evidence/M-J16-canvas.png).
2. **UR1207-LINK-SPACE-1 (MAJOR)** — A Markdown file link whose path encodes a space says an
   existing file "no longer exists" (FS-03.R51/R64; INV §11). An agent writes
   `[spaced](src/deep/nest/notes%20file.txt)` → activate it → the viewer shows `notes%20file.txt`
   and "that file no longer exists". The address carries `notes%2520file.txt`. The same file opens
   when the address has a real space. Expected: decode the link destination before resolving it.
   Reproduced twice, by click and by direct address. Evidence:
   [encoded](usability-review-2026-12-07-evidence/M-spaced-0.png),
   [decoded](usability-review-2026-12-07-evidence/M-spaced-1.png).

### Worth fixing

3. **UR1207-COUNTS-1 (MINOR)** — State summaries show raw keys and wrong plurals (FS-02, FS-20;
   INV §§2/8). The desktop group header reads `10 idle · 1 waiting_input` and, after a restart,
   `14 done` while every card says Stopped. The phone shows `1 agents · 1 idle`,
   `… · 1 waiting_input` and `Needs you | 1 items`. The projects canvas already maps states to labels
   (`ProjectDashboard.tsx` `projectStateCounts`). `projectDashboardData.ts` `stateSummary`,
   `CardGrid.tsx` and `remote/*Screen.tsx` do not. Evidence:
   [desktop](usability-review-2026-12-07-evidence/M-J4q-2-dash.png),
   [restart](usability-review-2026-12-07-evidence/M-restart-0.png),
   [phone](usability-review-2026-12-07-evidence/M-J20-9-needs.png),
   [1 agents](usability-review-2026-12-07-evidence/E-J20-19-withdrawn.png).
4. **UR1207-RECOVER-1 (MINOR; the requirement may need refining)** — After a server restart while
   an agent's question was pending, the chat shows the question **Cancelled** and also
   "This message may already have reached the agent — sending again may repeat it" with
   **Send recovered message** for `ask me`. The agent visibly consumed that prompt: it asked the
   question in reply. Inviting a resend risks a duplicate turn. The log records
   `delivery: unknown, reason: provider_error`. FS-03's recovery text keeps unknown consumption
   uncertain. Agent output within the turn could count as evidence of consumption
   (INV §§19/20). Evidence: [offer](usability-review-2026-12-07-evidence/M-restart-1.png).
5. **UR1207-CLI-HELP-1 (MINOR)** — `chuck agent --help` describes most subcommands as
   `<verb> conversation state` (`approve conversation state`, `list conversation state`, …), so
   the listing does not say what each does. FS-22.R1 asks for operation-specific help; each
   subcommand's own `--help` already has a real description (INV §8).
6. **UR1207-FIRSTCHAT-2 (MINOR; the requirement may need revisiting)** — The first-chat provider
   depends on which check finishes first. Both providers were ready and Claude was the configured
   default. Codex reported first, so the form opened with Codex selected while Claude showed
   "Checking…". Completing the setup would make Codex the default for new agents. This follows
   FS-04.R62 ("a late result never replaces the selection"), but a person who never chose Codex
   ends up with it. Observed twice with fake adapters (fresh and seeded homes); real-provider timing is unverified
   (INV §20). Evidence: [open](usability-review-2026-12-07-evidence/M-J2-1-open.png).
7. **UR1207-BADGE-1 (POLISH)** — The first-chat dialog's **SETUP** badge overlaps the top of the
   "Welcome to Chuck" heading at 1440×900 (INV §13). Evidence:
   [open](usability-review-2026-12-07-evidence/M-J2-1-open.png).

## Risk leads (not confirmed as user impact)

- `chuck task create --request-file` silently ignores unknown fields. A misspelled prerequisite
  field created an immediately running task instead of an armed one.
- A `tool_call` whose initial content carries a diff renders no diff, by design: diffs are reached
  through Files → Diff (FS-03.R2).

## Matrix maintenance (USABILITY-REVIEW §7)

- J3 still says a link outside the working directory refuses. FS-03.R64 (shipped 2026-09-30)
  allows it, so the charter is stale.
- No charter steps cover agent questions (FS-03.R124–R130, FS-20), skill autocomplete
  (FS-03.R121–R122, FS-20.A29–A30), shared-file mentions (FS-03.R123/R131), phone pull-up refresh
  (FS-20.A31–A32), phone runtime cycling (FS-20.A33), Ungrouped actions, the Agent Files header
  (FS-05.A33) or the Antigravity backend.
