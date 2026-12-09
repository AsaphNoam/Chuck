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
  ARCH-POST027-2 to -8 are closed. ARCH-POST027-1 stays open under the v0.28.0-only exception.
- **Verification:** Native, provider and device gates in
  [ACCEPTANCE-GATES.md](ACCEPTANCE-GATES.md) remain owed, including the v0.28.0 FS-09.A56
  Antigravity proof.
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

None. CI-QPAUSE-1 needs `/investigate-bug`. ARCH-POST027-1 blocks the next release. The Codex
`default_mode_request_user_input` precondition and credentialed question checks remain
in [ACCEPTANCE-GATES.md](ACCEPTANCE-GATES.md).

## Decisions needing input

None.

## Resolved decisions

- Keep the current HTTP error envelopes and provider model-ID ownership. Revisit each
  compatibility contract when there is a concrete caller need and a migration plan.
- Keep **Open agent** hidden after a failed launch or resume. Explain the pause and offer
  **Retry stage**, consistent with restart recovery.
- Treat an unechoed model or effort request as **Unconfirmed** where confirmation evidence is
  available. The current launch path discards that distinction before the UI sees it, so the
  display change is deferred. The operator approved using existing evidence only.

## Design consistency notes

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

### Chuck standalone product website

- **Scope** — human-requested README-based marketing page in `website/`; all README
  capabilities, six scroll-driven screenshot demonstrations, mobile presentation, reduced
  motion/pause controls, install command copying, and installation/update/privacy guidance.
  This is a standalone static site; the dashboard and application contracts are unchanged.
- **Verification** — `make check-specs`, `node --check website/app.js`, and `git diff --check`
  passed. Isolated Chromium checked six chapters, loaded images, overflow, command copying,
  disclosure controls and reduced-motion state at 1440, 768, 390 and 320px; no page errors.
  Independent rendered critique checked desktop and phone screenshots. Evidence and the
  browser harness are in shared project resources as `website-*.png` and `website-check.cjs`.
- **Delivery** — local static source only; hosting was not selected. Run instructions are
  in `website/README.md`. Screenshot overlays are labeled illustrative demonstrations.

### Project shared-resource links on paired phones

- **Scope** — PHONE-SCREENSHOT-LINK-1, FS-20.R65/A37 and TS-13.R22. Absolute links and inline
  images inside the chat agent's project shared folder open read-only through TS-05.R30. The
  agent's tracked files and the desktop project resource browser retain their own routes and scope.
- **Verification** — The paired-route tests cover the same untracked file from two chats, cross-project
  rejection even for an indexed path, traversal, symlinks and unauthenticated requests. Spec checks,
  both Go variants, the Go build, the embed build and all 1,528 UI tests passed. Chromium opened
  the original `phone-stopped.png` through both phone views with stubbed APIs and an empty tracked-file
  list. Screenshots are under `phone-resource-links-2026-12-07/` in shared project resources. Physical
  paired-device acceptance remains owed.

### Mobile chat Resume and model switch label

- **Scope** — FS-20.R43/A15. Stopped phone chats show a full-width Resume action below the
  transcript, with refusals beside it. The in-chat model button shows only the model name.
- **Verification** — `make check-specs`, the full UI suite, and `make embed` pass. Chromium at
  360/390/430px verified the button width and touch target, refusal and retry, composer return,
  and opening the runtime sheet with the model-only label. The browser used stubbed APIs.
  Screenshots are in the shared project resources under `mobile-chat-resume/`.

### Pipeline start Customize runtimes layout

- **Scope** — FS-14.R44/R80 presentation only. Each runtime row now puts its owner label on one
  line and Backend/Model/Effort/Speed on a wrapping line beneath it. The repeated "Frozen for this
  run" caption is gone; the dialog description already says that. Behavior and fields are unchanged.
- **Verification** — `make check-specs`, `npm test` (1528 passed) and `npm run build` pass.
  Chromium at 1024/1440px in Core and Studio checked six rows, including long stage labels and
  Think Tank seats, with stubbed APIs. Before/after screenshots and the capture script are in
  the shared project resources under `customize-runtimes-2026-12-05/`.

### Proposal card actions and delegated agent names

- **Scope** — FS-14.R51/A28 revised: proposal cards no longer render or expand the payload. Their
  primary actions are **Review proposal** (renamed from "Review exact Save/Start proposal"), which
  opens the approval surface that still shows the exact payload, and **Reject**, which now uses the
  primary outline in the destructive tone. FS-14.R39 restoration: delegated Stage work cards now say
  "assigned to {agent}". The run-detail work wire gains `agent_name` from the agent snapshot, and
  the card follows a live rename.
- **Verification** — `make test` (both Go variants), `make dist`, `make check-specs` and the full
  UI suite (1528 passed) pass. Chromium at 1280px with
  stubbed APIs checked the Templates proposal card and run-page Stage work cards. Screenshots and
  the capture script are under `proposal-card-agent-name-2026-12-05/`.

## Confirmed investigations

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

### Refresh ACP adapters and upstream delivery (`ece63832^..573737f8`) — **Fix model:** medium — Codex Sol 6.1/6.2 or Claude Opus 5.5.

Reviewed the [ready change](../ready-changes/refresh-acp-adapters-and-upstream-delivery.md)
against FS-09.R89–R91, TS-04.R119–R122 and TS-06.R37. Independently reapplied all six patches
to pristine target packages with zero fuzz and verified the pinned hashes and each patch contract.
Final Codex steering and async refusal contracts, focused Go tests and the Codex append baseline
checks passed. The independent full Go run hit sandbox loopback bind failures. The work commit
records passing full suites and build. Credentialed A57–A59 checks remain in
[ACCEPTANCE-GATES](ACCEPTANCE-GATES.md).

- **Must fix** **ACP-REFRESH-CLAUDE-FORK-CLEANUP-1** (medium) —
  `scripts/release/patches/claude-acp-0.115.1-complete-turn-fork.patch:18` preserves the new
  adapter's copy-then-open sequence. When opening the copy fails, such as after selecting an
  outdated Claude executable, the fork RPC rejects before returning the candidate ID.
  `internal/runtime/fork.go:75` cannot clean a copy it cannot identify. The staged adapter
  and real SDK left a nonempty copied transcript after an injected startup refusal.
  Give the adapter's copy owner best-effort cleanup on failed opening and assert the source
  survives and the candidate is deleted. The existing fake covers failure in the later
  `session/load` only (TS-04.R122, FS-09.R91, INV §§4/15/17).
- **Must fix** **ACP-REFRESH-CLAUDE-FORK-OPEN-1** (medium) —
  `internal/runtime/fork.go:38` and `:104` send different startup inputs on a managed Claude
  Clone or Edit. Claude ACP 0.115.1 starts the query inside `session/fork`; the subsequent
  load adds the source persona and Claude options under `_meta`, so the adapter tears down
  and starts a second query. Executing the staged adapter's fingerprint function on the two
  parameter shapes confirmed they differ even with empty added directories. SessionStart
  hooks can run twice and the first query starts without the source execution instructions.
  Use the same effective Claude startup inputs across fork and replay load where the adapter
  opens on fork, retaining replay and older copy-only peer support. Check a single native
  startup with the source instructions, MCP registration and required settings alongside the
  replay proof (FS-09.R90, TS-04.R101/R121/R122, INV §§2/10/12).
- **Must fix** **ACP-REFRESH-CODEX-FORK-CONFIG-1** (medium) —
  `internal/runtime/fork.go:104` and `:112` discard the newer configuration response from
  Codex's mandatory fork-point replay load. `applySessionConfig` then treats the earlier
  fork response as confirmation and skips the model, effort or Fast setter even if load
  reported a different effective value. A temporary ACP fixture confirmed the requested model
  on fork, reported a different model on load and refused the setter. Chuck admitted the
  candidate. Returning the load response in a temporary overlay made admission fail closed.
  Use the final setup response for settings while preserving the fork's proof and identity.
  Cover a refused required model and Fast fallback on this path
  (FS-09.R90, TS-04.R121, INV §§1/20/24).
- **Worth fixing** **ACP-REFRESH-QUESTION-META-1** (trivial/easy) —
  `internal/runtime/question.go:184` decodes optional request metadata with a typed
  `delivery` field. A temporary ACP fixture confirmed that a blocking form with
  `delivery:false` now declines as malformed. Read the async marker independently so the
  exact string `"async"` still gets `-32602` and other metadata is ignored
  (TS-04.R118/R119, INV §11).
- **Worth fixing** **ACP-REFRESH-PATCH-WHITESPACE-1** (trivial/easy) —
  `scripts/release/patches/codex-acp-2.13.0-quota-read.patch:12` makes the committed range
  fail `git diff --check`. Regenerate the hunk without the blank context line and recheck
  zero-fuzz application and the final digest (no invariant class).

### Phone chat View more with read-ahead history (`6b7a099d`) — **Fix model:** medium — Codex Sol 6.1/6.2 or Claude Opus 5.5.

Reviewed FS-20.R13 and TS-13.R18. The 95 focused UI tests and four targeted Go transcript tests
in each build variant passed. Independent 390px Chromium inspection used the production UI with
stubbed APIs. A ready page appeared on selection and the anchor moved by 0.25 CSS px. The
selection also triggered the expected live-window refetch from the page's anchor. Screenshots,
request traces and the component probes are under `phone-view-more-review-6b7a099d/` in shared
project resources. Physical paired-phone verification remains owed.

- **Must fix** **PHONE-HISTORY-REBASE-1** (medium) — `AgentScreen.tsx:876` drops the shown pages
  after three unsuccessful gap reads while retaining their prefetched page. After the fallback
  message, the next **View more** uses the abandoned anchor and replays the same failed recovery.
  Chromium reproduced this after a jump from 4,500 to 11,000 events. Reset the prefetched page
  with the shown history and verify the next read uses the latest window's edge (TS-13.R18;
  INV §§1/24).
- **Must fix** **PHONE-HISTORY-RECOVER-1** (medium) — `AgentScreen.tsx:794` replaces the older-page
  state when revealing a prefetched page and drops the successful gap recovery's cursor and read
  count. The next **View more** hides the latest tail and requests a gap read it already completed.
  Chromium injected a transient failure in that redundant read and the latest tail stayed hidden.
  Preserve recovery state for the retained bridge and assert that revealing the older page keeps
  the recovered tail visible without another bridge request (FS-20.R13; INV §§1/24).
- **Must fix** **PHONE-HISTORY-FLIGHT-1** (medium) — `AgentScreen.tsx:778` starts a prefetch on a
  cached remount before the agent reset at line 928 invalidates it and clears the in-flight claim.
  A second prefetch then starts while the first is still pending. A controlled cache-mount probe
  held the older responses and observed two simultaneous requests. Establish the agent/revision
  lifecycle before claiming a read and verify the remount keeps one older read in flight
  (FS-20.R13, TS-13.R18; INV §§1/5/16).
- **Must fix** **PHONE-HISTORY-RETRY-1** (trivial/easy) — `AgentScreen.tsx:780` suppresses a failed
  prefetch only for its original cursor. A single new event advanced the live edge from 1,511 to
  1,512 and triggered another read without a selection in Chromium. Keep failure suppression
  through same-revision live advances until **View more** is selected (FS-20.R13; INV §§16/24).
- **Worth fixing** **PHONE-HISTORY-CAP-TEST-1** (trivial/easy) — The three-window test at
  `AgentScreen.test.tsx:929` selects **View more** twice and checks that window three is still
  hidden. It can pass when the third selection or its cap is broken. Exercise all three
  selections with another page still available on the server, and assert no fourth older
  request and no remaining control. Use small independently defined windows for the interaction
  and keep the actual size checks at the wire boundary (FS-20.R13, TS-06.R35; INV §17).

### UR-2026-12-07 — end-to-end usability review of `81db4f30` — **Fix model:** medium — Codex Sol 6.1/6.2 or Claude Opus 5.5.

Steps, evidence and unexercised journeys are in the
[run report](../archive/reviews/usability-review-run-2026-12-07.md). All findings were confirmed in
the running product.

- **Must fix** **UR1207-FIRSTCHAT-1** (medium) — A relative or mistyped first-chat folder creates
  a broken project and locks the form. After a reload, a correct retry creates a second project
  and leaves the broken one on the canvas. Refuse an unusable folder before creating anything,
  or resume the created project across reload (FS-04.R64; INV §§8/19).
- **Must fix** **UR1207-LINK-SPACE-1** (trivial/easy) — A Markdown file link with `%20` in its
  path reports an existing file as "no longer exists" because the address is double-encoded.
  Decode the destination before resolving it (FS-03.R51/R64; INV §11).
- **Worth fixing** **UR1207-COUNTS-1** (trivial/easy) — Group and project summaries show raw
  state keys and wrong plurals on desktop and phone: `1 waiting_input`, `14 done` beside Stopped
  cards, `1 agents`, `1 items`. Reuse the canvas state labels (FS-02, FS-20; INV §§2/8).
- **Worth fixing** **UR1207-RECOVER-1** (medium) — After a restart during a pending question,
  the chat offers **Send recovered message** for a prompt the agent visibly acted on. Treat agent
  output in that turn as evidence of consumption, or refine the FS-03 recovery rule
  (INV §§19/20).
- **Worth fixing** **UR1207-CLI-HELP-1** (trivial/easy) — `chuck agent --help` lists most
  subcommands as `<verb> conversation state`. Use each command's real summary (FS-22.R1; INV §8).
- **Worth fixing** **UR1207-FIRSTCHAT-2** (trivial/easy) — With both providers ready, the
  first-chat form preselects whichever check finishes first, so Codex can replace a Claude
  default. This follows FS-04.R62 as written; decide whether the configured default should win
  when it is still checking (INV §20).
- **Worth fixing** **UR1207-BADGE-1** (POLISH, trivial/easy) — The first-chat **SETUP** badge
  overlaps the "Welcome to Chuck" heading (INV §13).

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

### ARCH-v028 — v0.28.0 architectural review — **Fix model:** difficult — Codex Sol 6.1/6.2 or Claude Opus 5.5.

Reviewed `55f258ec` against `v0.27.0`. Use
[the review evidence](../archive/reviews/architecture/v0.27.0-next-evidence.md) for reproduction
and closure scope. ARCH-POST027-2 to -8 were repaired in `25d5586f`, `80efb85e` and `85d01e3f`
and recorded in the receipt. Their credentialed and paired-device parts are in
[ACCEPTANCE-GATES.md](ACCEPTANCE-GATES.md). On 2026-12-03 the operator approved publishing
v0.28.0 with ARCH-POST027-1 open (“Antigravity is fine as is, we can fix it later if required”).
The gate admits it only for v0.28.0 after v0.27.0; it is not fixed or verified and blocks later
releases.

- **Must fix** **ARCH-POST027-1** — Antigravity is exposed in Settings and can be selected for
  unattended work. With ordinary approvals, `agy` 1.5.20 provides a display title and flattened
  name without the identity needed to prove the registered Chuck MCP server owns a task-report
  call. The correct fail-closed approval prevents unattended settlement. TS-04.R117 explicitly
  requires the packaged, signed-in FS-09.A56 result and unrelated-server control before shipping.
  Obtain trustworthy identity and both signed-in proofs, or defer the integration from the
  release with an approved scope change. Preserve ordinary approval for unproved origin
  (INV §§2/15). Shipped open in v0.28.0 by operator exception; the A56 proof remains owed.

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
