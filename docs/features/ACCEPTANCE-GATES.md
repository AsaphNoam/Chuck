# Chuck — acceptance gates still owed

Live list of native, provider, device and hosted checks that have not been run. One entry per
gate; remove an entry when its receipt exists. A gate that was run and failed is a finding in
[HANDOFF.md](HANDOFF.md#review-findings), not an entry here ([handoff rules](CHANGE-STATE.md)).

## Side Chat

On 2026-12-30 the operator deferred the two checks below for v0.34.0 only. Both remain owed.
The provider qualification operator owns the signed-in runs, and the paired-device operator
owns the physical phone run.

- **FS-25.A5, TS-17.R3:** On signed-in packaged Claude and Codex, verify an
  automatic native start, a transcript start on a busy first turn, independent tool and
  permission effects, Stop and native resume, and promotion. Record separate receipts for native cuts from a
  fresh adapter, proving replay through completed turn K and exclusion of K+1 before
  Follow Parent delivery. Claude ACP 0.115.1 passed 20 synthetic helper replays.
  Codex ACP 2.13.0 refused the in-progress standard cursor in the offline fixture.
  If a provider needs a metadata cut, obtain operator approval before enabling it.
  Offline receipts are in project resources under `side-chat-42a0c57f/`.
- **FS-25.A1/A6, TS-17.R14:** On a physically paired phone, verify touch navigation,
  draft recovery, child-specific attention and permission routing and Follow Parent.
  Chromium used authenticated paired routes against isolated fake ACP.

## Five-message chat queue

- **FS-03.A102–A103, TS-08.R186:** Native paired-device interaction remains unverified for
  queue disclosure, revision conflicts, attachment recovery, and reload during draft handoff
  or a tracked Send. The rendered journeys used Chromium's iPhone 13 emulation through
  authenticated phone routes. Desktop browser and isolated-provider receipts cover the
  queue, draft, quota and delivery boundaries in the [review handoff](../archive/state/HANDOFF-through-2026-12-25.md#five-message-chat-queue).

## Other gates

- **Each release, before tagging (TS-06.R52, FS-09.A75).** Run
  `bash scripts/release/check-antigravity.sh` on Apple silicon and record the
  version and results. Release CI repeats the check. This uses a placeholder
  API key and leaves the personal-account and WSL2 rows below open.

- **Antigravity chat (FS-09.A56, planned):** Run packaged Chuck with a personally
  signed-in, installed `agy`. Verify chosen model and persona, that a scoped task result under
  ordinary approvals waits for approval, unrelated-tool approval, cleanup and model restoration
  on resume.
  The v1.5.20 loopback fixture used a placeholder key and exercised a stand-in MCP tool. On
  2026-11-29 the checkout's runtime, with a signed-in `agy` 1.5.20, covered start, appended
  prompt, `--add-dir`, model readback after load, history on resume, run_command allow/deny
  and Stop cleanup of both processes. Unattended Chuck-action settlement stays gated (TS-04.R117):
  no 1.5.20 permission frame proves origin.

<a id="antigravity-chat-control-and-coordination-activation"></a>

The provider qualification operator owns the open packaged signed-in **Antigravity chat
control and coordination checks** (FS-09.A56/A64). Record the pinned executable identity
and negotiated contract in each receipt. The local fake-ACP profile provides fixture evidence
with production activation gated.

- **Coordination and skill invocation (A64).** Invoke a real project skill and trace mail,
  wake, ordinary approval, result, dependent stage and room participant/judge exchange.
  Exercise an unrelated approval. Prove that approval preserves the originating handle
  and turn on the real MCP invocation and that denial or cancellation delivers no report.
  Include a held delivery that arrives after same-generation reassignment.
- **Native operations (A64).** Qualify each supported outbound operation separately.
  Record Steer's idle no-consumption and lost-reply behavior, attachment MIME and byte
  limits for the executing model and session, native inline skill syntax, and targeted
  Stop's exact method, address and matching terminal carrier. Exercise withdrawn
  advertisements and older builds alongside queued Send and ordinary approvals.

- **Antigravity setup and model selection (FS-09.A60, TS-04.R130):** On a physical Mac
  with packaged Chuck and isolated Chuck homes, complete terminal-attached Google sign-in
  and launch a non-default model. Repeat with a custom backend ID, provider-model aliases
  and a different saved default. Record the installed 1.5.20 fallback and identify a signed-in
  candidate for structured discovery. Confirm selectable model IDs, model and persona on
  launch, model readback on resume, and effective permission choices. Effort and Fast stay
  unavailable until the actual ACP interface demonstrates model-specific choices and readback.
  Fixture evidence does not establish the newer CLI's structured model schema or model access.

<a id="antigravity-quota-activation"></a>

- **Antigravity quota display (FS-09.A61, TS-04.R131):** In an isolated environment, use the
  exact selected executable and a dedicated signed-in subscription profile where needed.
  Verify bounded structured `agy usage --json`, positive standalone-to-ACP account and quota
  route equivalence across rebind, and exact native model-group membership. Record redacted
  evidence and verify zero conversation, model-turn and approval effects. Live display stays
  unavailable on unqualified routes. Display can activate independently of recovery. Working-tree
  Chromium covers the four fixture-backed surfaces. Repeat the enabled display on the packaged
  Mac and paired phone when the native attribution receipt is available.
- **Antigravity quota recovery (FS-09.A61, TS-04.R131):** On packaged Chuck with an isolated
  signed-in profile, capture real typed terminal subscription exhaustion on the current root
  turn. For known-reset recovery, prove the applicable reset for all blocking windows and
  selection continuity through Resume. For isolated-check recovery, separately prove the
  same account/route and model/group, provider-enforced isolation from ambient tools, hooks and
  MCP, a real target-model result and exact cleanup or proven non-persistence. Each enabled path
  needs one current-owner continuation with ordinary approvals and existing limits. Keep
  unqualified paths held. Use legitimate quota interruption without changing provider limits.

<a id="antigravity-history-activation"></a>

The provider qualification operator owns the following **Antigravity history gates**
(FS-09.A62, TS-04.R132). Use packaged Chuck on a signed-in Mac with the identified `agy`
executable, ACP interface and provider/auth scope, and an isolated disposable conversation
and workspace. Record one native receipt per route. Keep each route unavailable until its
receipt qualifies it.

- **Head Clone and latest-reply Fork from here:** Prove a stable successful native head, an
  independently resumable child with confirmed setup and scope, and attempt-owned cleanup or
  non-persistence across lost replies and restart. Exercise both entry points.
- **First-message Edit:** Prove the native fork advertisement prerequisite and fresh replacement
  from the original frozen context with retained attachments. Verify one revised submission
  and recoverable text after interrupted setup. Verify attempt-scoped cleanup of an
  acknowledged unpublished candidate across restart, with the original conversation intact.
- **Earlier Fork from here:** Qualify one historical point format and prove the final child's
  complete selected turn, including the tool tail, against both adjacent boundaries. Apply the
  head route's child ownership, setup and interruption requirements to this route as well.
- **Later Edit:** Prove conversation-only rewind and complete same-session load that distinguishes
  cut from uncut history. Check file/tool effects, interrupted writes and full restart for
  running and stopped chats, and the zero-or-one replacement dispatch outcomes in FS-09.A62.

The [fixture-backed implementation](../ready-changes/antigravity-history.md) exercises
Chuck's handling of the four routes with fake ACP and isolated homes. The installed `agy`
1.5.20 initialize-only baseline lacks
fork and AIR rewind advertisements. The [design review](HANDOFF.md#antigravity-history-design-review)
records the evidence and candidate sequence.

<a id="antigravity-follow-up-activation"></a>

The provider qualification operator owns two independent **Antigravity Follow-ups gates**
(FS-09.A63, TS-04.R133), after the [design findings](HANDOFF.md#review-findings) close.
Use packaged Chuck, an identified installed `agy` executable and ACP interface, an isolated
signed-in provider scope and disposable workspace. Record the effective model, actual route,
latest-correction result, provider-enforced tool restrictions and disposal evidence per route.
Keep each route unavailable until its own receipt qualifies it.

- **Fresh on the originating model:** Prove the isolated scratch profile excludes ambient tools,
  hooks, plugins and external MCP. Verify attributed bounded transcript reads, or qualify the
  excerpt-only profile with retrieval withheld. Generate from the frozen prefix while the parent
  is busy or stopped. Exercise timeout, cancellation, lost allocation acknowledgement and restart.
  Check provider history, cleanup and unchanged parent input, transcript and registration.
- **Native isolated branch:** Separately prove the complete frozen native boundary, effective
  model, independent restricted lifetime, private result and exact disposal or non-persistence.
  Exercise lost allocation acknowledgement and restart before child recording, with the parent
  intact. When fallback is eligible, verify cleanup precedes the independently qualified fresh
  route. Record cache usage only when the provider supplies it.

- **ACP adapter refresh (FS-09.A57–A59, TS-06.R37, TS-04.R119–R122):** credentialed runs on the
  packaged Claude ACP 0.115.1 / Codex ACP 2.13.0 stack
  with each current installed CLI under TS-06.R51, recording versions, platform, auth mode and
  patch artifacts. Combine persona/workspace, launch/resume, required settings (initial
  `configOptions` readback, refused model, Fast fallback), Codex fresh-session `systemPrompt`
  append, permission, question (Codex async form refused outside eligible interactive chat), scoped
  coordination and Steer (idle `promptRequired`, running `injected`). Capture live and replay
  native-child events on the legacy AIR route, one retained-context Edit/Fork per provider
  (turn ending in tool output), one quota read per provider, the Claude absorbed-prompt
  settlement, an outdated Installed Claude Code (< 2.1.328) refusal → repair → retry, and an
  upgraded home with customized backends and a pre-refresh fork point. 2026-12-09 evidence is
  automated only: staged assembly contracts, captured initialize fixtures and fake-runtime tests;
  a real Codex `session/new` probe needs sign-in.

- **Asynchronous Codex questions (FS-03.A111–A112, TS-04.R146–R147):** on the signed-in
  packaged Codex stack, ask for preferences during a search, submit a partial answer
  while the original turn is active, and verify explicit consent for an idle follow-up.
  Record which native turn receives each answer. On a physically paired phone, verify
  the name-only push targets the exact card and that an answer on desktop closes the
  stale action on phone. The bundled-adapter race probe and paired browser flow used a
  controlled native process. Evidence is in project resources under `async-codex-questions/`.

- **Agent questions (FS-03.A101, FS-20.A35 device part):** with the pinned, unpatched adapters
  (claude-agent-acp 0.85.1, codex-acp 2.1.1), have Claude ask through `AskUserQuestion` and Codex
  through `request_user_input` in Plan mode. Answer one, skip one and let one time out, and
  confirm each agent continues with what it received. Accept Claude's refusal-fallback offer and
  confirm the header, quota attribution and a Stop/Resume all show the reported model
  (ARCH-POST027-3; fake ACP covers the recording). Confirm that Codex asks nothing in default mode
  unless its own `default_mode_request_user_input` feature is on. On a paired iPhone, answer a
  multi-field question with the keyboard open, confirm the push names the agent only, and lose a
  Submit race to the desktop on a question older than the transcript window (ARCH-POST027-8).
  Desktop notification: with permission notifications muted, a question raises no toast
  (ARCH-POST027-2). So far there are
  fake-ACP runtime, HTTP, CLI and paired-route tests, and stubbed rendered desktop (four skins)
  and 360 px phone journeys (`project-resources/…/question-card-2026-12-02`).

- **First chat (FS-04.A41–A42, FS-10.A15):** on a clean home with the packaged runtime,
  start one first chat with each provider's existing native sign-in, and recover a missing
  CLI through external installation and recheck (FS-09.A70). Deterministic provider and fake-ACP
  evidence cannot establish native authentication, packaged executable resolution or model access.

- **Inline task assignments (FS-16.A44, FS-18.A19 sample):** pinned Claude and Codex smokes:
  a fresh task launch with project-skill syntax and no reporting prose; an existing-agent and a
  resumed task whose heading keeps the instruction from replaying as a native command; an aware
  worker reporting from the inline assignment with no lookup; an unaware worker given the same
  data with no fallback advice; one worker-then-delegate reading sample. Only the fake-adapter
  delivery tests exist so far.

- **Project Files and Finder (FS-11.A10, FS-03.A94):** on a Mac with the built binary, reveal a
  project file from Files and a chat file from its transcript link and tracked row, and confirm
  Finder selects the exact file. Also run the Files journey against the real server with real
  symlinks and an unreadable folder. So far there are server tests with an injected reveal runner
  and a stubbed-API rendered journey (`ui/scripts/project-files-render.mjs`, 59/59).

- **Shared-file mentions (FS-03.A97):** have a real provider agent open a shared file from
  the received mention, including a path with spaces. Embedded Chromium and fake ACP
  verified exact quoted delivery and desktop viewer activation with a real prefix file.

- **Quota snapshot (FS-09.A49/A52):** one bounded credentialed read each on packaged Claude and
  Codex, compared with the provider's own usage display (window identity, percentage, reset
  instant). Real `get_usage` with `skipBehaviors` and real `account/rateLimits/read` shapes are
  unverified. Rendered 2026-11-12 in independent Chromium (working-tree UI, real binary, isolated
  home, fake ACP): the complete state at 1024px, 1440px and the 390px phone page in Core and
  Sky & Grove showed no overflow, a visible focus ring, keyboard opening and no request on
  open. Stale, partial and unavailable states were not rendered. The phone page was loaded
  without real pairing. After QUOTA-FORK-7 the phone summary measured 390×44 in Chromium
  (isolated markup with the real stylesheets, not the full phone page). The Claude adapter now
  forwards only window members; the `model_scoped` decode is fixture-verified only.
  Follow-up review of `76a8e23b` passed embedded Chromium at 1024 px desktop and 360 px paired
  phone across four appearances. Fake ACP supplied both percentage windows and known reset and
  continuation instants for the appearance checks, plus partial, stale, unavailable and isolated
  Codex snapshots for state checks. Evidence is in shared resources `subscription-quota-review-76a8e23b/`.
  Review of `fe9c2bc6` passed embedded Chromium with a fake Codex weekly-only snapshot at
  1024 px desktop and 360 px locally paired phone across all four appearances. The shared
  disclosure omitted the 5-hour row and showed the Weekly amount and local reset. The phone bar
  showed the Weekly amount, and opening the disclosure issued no provider read. Desktop checks
  confirmed that 0% used still renders as 100% left with a missing 5-hour reset, and that an
  unknown Weekly window retains its percentage and reset placeholders. Screenshots and logs are
  in shared resources `review-weekly-only-quota-fe9c2bc6/`. Credentialed packaged-provider
  reads and physical-phone verification remain open.
- **Absorbed prompt settles (TS-04.R114, FS-03.R8):** on assembled packaged Claude `+chuck.4`,
  start a background command, then send mail or a prompt while its `task-notification` cycle is
  answering. Confirm the agent returns to Idle once that cycle ends. Evidence so far is the
  scripted-SDK contract test only.
- **Edit the last message (FS-01.A43, TS-04.R113, FS-22.A10):** on the assembled packaged Claude
  (`+chuck.4`) and Codex (`+chuck.3`), edit the third message of a three-turn chat and ask the
  provider for the revised message and an earlier fact (retained context, omitted old reply),
  including a kept turn that ended in a tool result; a second Edit of the replacement, forking
  the kept turn from the original native session; first-message Edit from fresh context; the
  rendered desktop editor journey. Fake-provider, adapter-contract and component evidence only so far.
- **Rewind Edit and cursor Fork from here (FS-01.A45/A46, TS-04.R126–R129):** on packaged
  Claude ACP 0.115.1 and Codex ACP 2.13.0, edit the latest message of a three-turn chat and
  confirm the provider session id is unchanged, the provider recalls an earlier fact and the
  revised message but not the replaced reply, and the revised turn's cached-input share. Refuse a
  rewind for each provider reason; exit the adapter before and after it applies a rewind; Edit
  after Stop and after a dashboard restart; a Claude message starting with `/`. Fork from here on
  the middle turn of an unverified-version runtime, and record the first-turn cached-input share
  of a Clone and of a Fork from here (Claude below 90% is a finding). Render the desktop Edit
  journey, the editing-in-progress notice and the new reasons. After these pass, retire the R113
  later-turn fork-candidate path, the `completeTurnForkVersion` advertisement and both
  complete-turn fork patches (TS-04.R127). Fake-provider evidence only so far.
- **Fork from a message (FS-01.A40):** one bounded credentialed fork each on packaged Claude and
  Codex proving the new provider context ends at the chosen turn; Codex must also accept the
  proof-only `session/load` of its fork. Rendered 2026-11-12 in the same run at 1280px in Core:
  enabled and disabled Edit and Fork from here, both confirmations, navigation, Edit's unsent
  text and the unchanged source passed. Keyboard-only menu use, Sky & Grove and the dashboard
  pane were not rendered. Re-render the disabled Edit on a message sent mid-turn and a copied
  turn's reason (QUOTA-FORK-2/4 are component/API-tested only).
- **Mail detail (FS-06.A33):** independent Chromium used the built UI, an isolated Go server,
  fake ACP, real MCP send/read and fixture tool-call events. The unfinished send disclosures
  rendered Markdown and a refusal at 1024px in Core. Keyboard expansion and Markdown layout
  also passed at 1024px/1600px in Sky & Grove.
  The authenticated 390px phone view expanded received and read mail. Received bodies remained
  available after mailbox expiry and archive reload. The completion detachment is repaired and
  covered by projection tests (2026-11-13). Re-render completed, archived and phone activity
  end to end. The physical paired-phone check, including tapping the 44px Mail button, remains
  owed.

- **Think Tank templates (FS-21.A43–A45, TS-14.R33):** independent Chromium on the built
  desktop bundle and isolated fake-ACP server passed load, unavailable-persona repair, long-row
  layout, declined replacement, room instruction disclosure and room save dialog at 1024px/1600px
  in all four appearances. Core also passed keyboard focus restoration, draft save without a goal,
  active/ended room save and increased-ceiling reload. A saved existing-chat row launched as a
  fresh destination chat and the source template remained intact.
  Chromium reproduced TT-TEMPLATE-3 and TT-TEMPLATE-4. The state tests cover source deletion.
  Recheck the affected rendered paths after repair and exercise A45 with fake-provider turns
  through retry, closing and synthesis plus the SSE check in TT-TEMPLATE-1. The focused Go suites
  and 78 component tests passed.

- **File freshness/editing (FS-03.A86–A88):** actual Chromium desktop live/archive/room/Focus
  journeys and the real phone bundle at 360/390/430px pass. Phone SSE/tracked-file admission was
  fixture-controlled; physical-device, real paired reconnect and non-Chromium gates remain open.

- **FS-03.A85 native default browser:** JXA lookup ran but this environment has no configured
  default web browser. On a normal Mac, right-click a self-contained HTML file and select
  **Open in browser**; confirm the original file opens in the default HTTPS browser (even when
  `.html` is associated with an editor). HTTP dispatch, retained sources, remote refusal, native
  argv/timeout/error handling and in-app live/archive/room rendering are automated evidence only.

- **GOAL-LED evidence (FS-14 §6):** A61 run-start-to-notification browser journey; A64 live
  desktop/phone composer and attachment restart checks. The paused chat answer with attachment
  reached fake ACP and durable history. The original field report of an approval refusal remains
  unidentified. A67 fake-provider invocation-reason capture; A68
  bounded packaged Claude/Codex automatic-replacement probe (credentials).
- **QUOTA-RPC live receipts (FS-01.A37/A39):** with credentials under a real quota refusal,
  record one bounded Claude and one Codex terminal-RPC receipt (category value, wording) and the
  resulting automatic continuation at reset plus one minute. Fixtures are captured/source-backed only.

- **Pipeline worktree packaged probe (TS-09.R65):** with credentials, start an isolated run from
  the packaged app and confirm a Claude and a Codex stage agent actually run (and resume) in the
  run checkout; fake-provider capture and real-Git fixtures pass.
- **BROWSE-LAT native picker:** JXA activation probe took 0.10s versus AppleScript's 2.29s,
  and a real JXA panel returned `User canceled. (-128)`. Computer use could not target the
  osascript panel. Still verify selection returns a usable absolute path, the panel appears
  over the browser, and click-to-visible-panel timing; activation-only timing is not panel latency.

- **BORING-NIGHT rendered evidence (FS-12.A42):** Settings/Appearance, live switch, reload
  persistence, the project dashboard with busy/idle/error cards, the agent screen, a Go code
  block, a diff fence and a Mermaid diagram were rendered in Chromium (review 2026-10-31). An
  xterm terminal (selection uses `--ad-action-secondary` `#b3d2ea` under `#cedbec` text),
  overlays/permission prompt and the phone Theme select are not yet rendered.

- **Phone skill suggestions and inline names (FS-20.A29, FS-03.A96):** on paired iPhone and
  Android, open suggestions with the software keyboard up, scroll a long list, tap a skill and keep
  typing; confirm the popup stays above the field and the caret lands after the blue name. TS-08.R177
  defers detection during IME composition, so check that Android keyboards that compose whole words
  still open suggestions. For SKILL-PICK-IME-1 on Android Chrome, type `/work` in an empty draft,
  tap **Work**, type `after`, and press Space. Verify the keyboard stays open, the blue `work`
  stays intact, and ordinary keyboard correction still works in the following text. The operator
  waived this physical Android check for v0.30.0 on 2026-12-22, for v0.31.0 on 2026-12-24 and
  for v0.32.0 on 2026-12-26. It is resolved by waiver for v0.32.0 and has not been run.
  On 2026-12-30 the operator renewed the waiver separately for v0.33.0 and v0.34.0.
  Each waiver covers that version only.
  Physical evidence remains owed. Also accept
  a real Codex `$` skill and a Claude command against live
  adapters. Rendered Chromium evidence with a stubbed API: `ui/scripts/skill-names-render.mjs`,
  40/40 (desktop in all four appearances; phone at 360/390/430px).

- **FS-03.A80–A82 / FS-20.A28 / FS-21.A42 (file tabs):** physical-phone touch reordering and
  reconnect, non-Chromium engines, and rendered proof of the 500-total/2 MiB limits and the
  storage-unavailable notice (unit-tested only) remain owed.

- **FS-20.A31–A32 (bottom pull to refresh):** the circular-arrow feedback, captured pull/reversal,
  eased entry and stop over about 40% of the viewport height, pulls with an idle focused
  composer (keyboard open), cancellation and reload on a paired iPhone Home Screen app and
  Android Chrome remain owed.
  Focused tests cover touch logic; the stubbed phone-browser harness covers native Chromium
  touch freezing/reversal, cancellation, resumed scrolling, one reload per armed release,
  four-appearance feedback, indicator travel and normal/reduced-motion refreshing states.

- **ASF-2 native/device receipts:** deterministic fake-ACP wire counts, HTTP/CLI/component checks,
  and isolated desktop Chromium withdrawal/unknown-recovery journeys establish the repaired input
  boundaries. They do not establish credentialed Claude/Codex consumption timing or a physical
  phone's background/reconnect behavior. Keep those existing native/phone gates open.
- **Earlier carried checks:** phone component proof for definite-refusal Retry, live Claude
  receipt for late tool input, and rendered verification of the withdraw failed-recovery-read
  tail notice remain owed.
- **ASF-1 live setting receipt:** credentialed mid-turn effort/fast application remains unverified.
- **Test limits:** the two runtime cancellation tests that failed
  under `-race` were repaired by ARCH-v019-2 (`-race -count=20` passes).
- **Timed starts on a real Mac:** native sleep through a start time and a time-zone change
  across restart are proven only by store/fake-clock tests; no native macOS receipt exists.

<a id="antigravity-terminal-activation"></a>

- **Antigravity terminal (FS-09.A65, TS-04.R135).** The provider qualification operator owns
  independent packaged, signed-in receipts for Launch with safe Stop and abrupt exit, Resume,
  chat-to-terminal Switch, and terminal-to-chat Switch. Each receipt binds the exact executable,
  model, effective launch and auth contract, driver and history direction. Verify launch-scoped
  hooks, additive persona and roots, ordinary approval wait and settlement, root prompt and turn
  evidence, persisted identity and exact restore/cleanup. xterm also requires detached drain and
  two-viewer fan-out. tmux and iTerm2 each require the native view and FS-07.A12 receipt below.
  The documented Antigravity CLI still lacks a qualified launch-only carrier and root/turn
  evidence contract. All four routes remain disabled.

<a id="antigravity-configuration-activation"></a>

- **Antigravity native configuration (signed-in FS-09.A66, TS-04.R136).** The provider
  qualification operator owns the installed, signed-in launch and resume receipt for inherited
  and overridden models. Use packaged Chuck, an identified executable and ACP route, and an
  isolated signed-in setup and workspace. Record actual user/project scope and model readback,
  native file preservation, and the qualified operation. Bound native execution stays unavailable
  until that evidence qualifies it. The isolated reader and fake-ACP evidence are recorded in
  the [implementation review handoff](../archive/state/HANDOFF-through-2026-12-25.md#antigravity-configuration-implementation-review).

- **Antigravity model import (FS-09.A73–A74, TS-04.R150–R151).** The provider qualification
  operator runs packaged Chuck with a disposable signed-in home on Mac and WSL2. Compare
  the saved model IDs with the installed provider's list and launch a non-default choice.
  Qualify pre-session ACP advertisement, scope and cleanup separately in that disposable
  environment. CLI discovery uses the saved refresh route while ACP discovery awaits
  qualification.

- **FS-07.A12 — real tmux/iTerm2 ownership receipts (ASW-3):** neither tmux nor iTerm2 is
  installed on the implementing machine. On a host with both: two terminal agents against an
  already-running tmux server and a real iTerm2 launch; verify each CLI's environment/hook identity,
  native SessionStart → Stop → Resume, Cancel, Stop, viewer detach versus CLI exit, descendants and
  dashboard crash → Stop/Switch. Fake tmux/osascript fixtures (`drivers_test.go`) and the real-PTY
  bootstrap tests do not close this. Also unverified: iTerm2 shells that do not lead their own
  foreground group would now refuse launch (fail-closed) rather than run.

<a id="antigravity-distribution-activation"></a>

Antigravity distribution cancelled. Installed Antigravity qualification remains independent.

- **FS-16.A33 — task reporting under real provider policy:** run a credentialed sequential
  workflow (Claude `/work` → Codex `$review` → Claude `/fix` as tasks); each assignee must read
  its task and record `report_task_result` without supervisor prompting, and a late native
  background continuation must leave the card idle (FS-01.R52).

- **FS-20.A18 — phone group-header New agent:** independent phone-entry browser rendering
  passes, but the stubbed API journey does not prove accepted launches propagate to desktop and
  another phone. The two-device 390px journey for this entry point (including offline disable) is
  owed.

- **FS-20.A17 — phone conversation recency:** embedded Chromium with fake ACP verified ordering,
  sections, counts, collapse and layout (shared resources `mobile-recency-review-2026-12-01/`).
  Physical paired-device verification is owed.

- **FS-20.R13 — phone View more history:** on a paired phone, select **View more** until
  it disappears on a long chat. Confirm the start of the conversation shows, no reply is cut at a
  window edge, each read-ahead window appears without a wait and the reading position
  holds. Component tests and stubbed 390px Chromium (shared resources
  `phone-view-more-review-6b7a099d/`) pass.

- **FS-20.A37 — phone shared-resource links:** on a paired phone, open a linked and an inline
  untracked PNG in the project's shared folder from two chats, including a filename with `#`, and
  confirm a read-only preview and refusal for another project's resource. Paired-route tests and
  authenticated 390 px Chromium (shared resources `shared-resource-link-review-2026-12-09/`) pass.

- **FS-20.A36/A38 — phone quota line and project heading:** `AgentScreen` and `ProjectScreen`
  tests passed. At 360 px, Chromium with stubbed data verified the chat hairline and Weekly
  countdown, quota rings for a backend running in another project, and visible staleness at
  zero in all four appearances (shared resources `phone-project-quota-review-2026-12-10/`).
  On a paired phone, verify both surfaces while Claude and Codex run in different projects.
  Check the Weekly-only display and the countdown or stale state after a reset.

- **FS-16.A34 — live Chucky group placement:** ask Chucky to delegate work into a new group and
  confirm the launched agent lands in it; fake runtime and tool tests do not claim real-provider
  adoption.

- **Mobile annotation parity independent rendered review (`/design` rendered inspection):** the review's
  `phone-render.mjs --annotation-check` attempt failed to bind `::1:5199` with `EPERM`.
  Approval-capable independent browser execution remains required; the implementer's stubbed
  browser journey does not close this review gate.

- **FS-13.A19–A21 / FS-20.A27 (mobile annotation parity):** paired iPhone and Android native
  long-press selection inside events and tracked files, then Annotate, with the keyboard open
  over the tray (delivery/errors reachable). The stubbed `phone-render.mjs --annotation-check`
  journey uses programmatic ranges and a short viewport, so it cannot close these.

- **FS-03.A71–A75 (`/design` rendered inspection):** independent real-browser review remains partial. The
  2026-10-19 formats review successfully ran the approved loopback harness independently:
  `file-reader-journey.mjs` passed 981/981 checks across live/archive at 1024/1440/2137px in all
  appearances, including slow Reload and the boundary regression sweep. The existing room viewer,
  dashboard/phone navigation and native transcript anchoring still need independent receipts.
  The fixer's earlier `file-reader-journey.mjs` (with a
  review-regression journey: boundary sweep, slow Reload, tab leave/return, agent change) passes
  963/963 post-fix, and its boundary sweep crashes the pre-fix stage (evidence in shared
  resources `roomier-file-reader-review-2026-10-17/render-postfix/`). Check live/archive/room
  surfaces, the dashboard overlay and unchanged phone/dashboard
  navigation across widths/appearances, including slow Reload, resizing across the ~992px
  docking boundary, late diagrams, nested launch failure/retry, focus return and transcript
  visible-event/follow continuity through width reflow (native anchoring is unproven there).

- **FS-06.A29 / TS-04.R94:** bounded credentialed Claude and Codex receipt that `stop_agent`
  waits for Approve once under each provider's most permissive mode. **FS-06.A30:** real-browser
  desktop and paired-phone peer Stop journeys (reload while pending, Deny, Approve, later Resume).

- **FS-01.A7/A8 / TS-02.R48:** live Claude/Codex cross-backend handoff → immediate Stop/wake,
  explicit model → Stop/Resume, restart, completed target turn and native compaction. Regression
  wire capture and fake compaction notice prove Chuck's bridge delivery/lifetime, not effective
  live-provider context adoption. OpenCode handoffs now refuse before teardown pending
  verified model/primer delivery; its existing FS-09.A6 gate remains owed.

- **FS-20.A22–A24 / TS-13.R30:** paired iPhone Home Screen app and Android browser
  background-return journey (stalled stream, outage, revoked pairing). Simulated/browser proof
  passes; the device suspension cause is still unreproduced.

- **FS-03.A67 / TS-04.R92:** live Claude/Codex permission-mode receipt. Claude 0.59.0's mode
  option is source-checked only; the Codex mode shape is unverified.

- **FS-01.A28/A31/A33/A34:** bounded packaged/installed Claude/Codex terminal-quota receipts:
  real reset text/`_claude/rateLimit` wire, actual continuation, and isolated checks proving
  same account/model, Claude non-persistence, Codex `/rename` + archive, the dotted
  `CODEX_CONFIG` `mcp_servers.<name>.enabled:false` overlay and no auto-title turn. Parsers follow
  pinned formatter source; fake-provider/browser proof is not live delivery evidence. Include a
  Think Tank turn that reaches quota after the operator requests End.
- **FS-14.A50 / FS-21.A31:** bounded packaged Claude/Codex Think Tank stage probe (start → fresh
  participants → judge → accepted output → next stage). Fake-provider E2E and the 318-check render
  pass are not live receipts. **FS-14.A49** restart/race matrix and **FS-21.A32** live Stop-cancel
  race remain planned.
- **FS-21 / TS-06.R33:** credentialed Claude/Codex Think Tank smoke covering room read/submit,
  addressed input, approval/denial, private Send/Steer, native resume, end-only judge, and retained
  exact result. Fake-provider journey and automated/race closure passed; live receipt is owed.
- **FS-21.A49–A52 / TS-14.R40:** credentialed Claude/Codex supervision from ordinary chat,
  including options, room and template reuse, attributed input, judge repair, new annotation
  recipients and replay. Registered MCP tests cover the fake-provider path. Built desktop
  attribution receipts are under `think-tank-controls/` in project resources.
- **FS-02.A46 / A27:** real-browser toast and macOS notification clicks; six-tab shared-stream,
  J14 real-browser, and Sky & Grove with Codex capabilities.
- **FS-14.A54:** packaged Claude/Codex probe that a standing owner/dedicated coordinator adopts
  shared orchestrator instructions; fake delivery capture is not a live receipt.
- **FS-18.A12/A13:** six manual role scenarios and role-free follow-ups on pinned Claude/Codex;
  credentialed fresh/resumed Claude native-preset adoption (pinned adapter 0.85.1 only proves
  the `_meta.systemPrompt` request, not live adoption). ASR-I below adds a bounded paired
  performance experiment; no native-versus-Chuck quality or latency comparison has run.
- **FS-20.A1/A5/A6/A8:** real tailnet, Android, iPhone, and `pmset -g assertions`; iPhone Home
  Screen PNG touch icon is absent. The combined 390px dashboard/project/agent-management/Files/
  Commands-retired journey remains owed; fast-mode picker and Continue on approval pause remain
  outside the fake-provider coverage.
- **TS-06.R21:** credentialed Claude/Codex login/chat.

<a id="wsl-2"></a>

- **Windows 11 with Ubuntu on WSL 2 (FS-10.A20–A21, TS-06.R47).** The release owner
  needs the same Ubuntu archives as R44 and disposable test distributions. Record
  Windows build, WSL version, distribution, CPU, archive SHA-256 and browser per row.
  Keep authorized provider sign-in and chat receipts separate from marker tests.

  | Windows 11 | Ubuntu LTS | Install and access (A20) | Work and recovery (A21) |
  | --- | --- | --- | --- |
  | x64 | 24.04 | Owed | Owed |
  | x64 | 26.04 | Owed | Owed |
  | ARM64 | 24.04 | Owed | Owed |
  | ARM64 | 26.04 | Owed | Owed |

  - Follow the [guide](../wsl.md) from fresh and existing setups. Include a non-default
    distribution, display present and absent, scripted install, update, rollback,
    default and custom ports, Windows port conflict and unavailable forwarding.
  - Put Windows shims first on PATH. Check symlinks, explicit provider and login
    overrides and Linux markers. Use a Linux-home repository. Verify REST,
    SSE, terminal WebSocket input, approval, file save and browser reconnect.
  - For ARCH-POST030-3, keep a chat and terminal running across host sleep and
    a WSL clock correction. Check both survive periodic reconciliation, then verify
    Stop and restart against the recorded boot ID and start ticks.
  - Record history, task owner and provider inputs. Terminate only the disposable
    distribution mid-turn. Restart as the same user and compare the API and browser
    with the saved evidence. Check for stale processes, duplicate prompts and
    cross-distribution routing. Never shut down all distributions.
  - Linux fixtures passed on Ubuntu 24.04 and 26.04 ARM64. The 24.04 ownership
    tests also passed with the race detector. Windows access remains unverified.

<a id="ubuntu-lts-releases"></a>

- **Ubuntu LTS releases (FS-10.A17–A19, TS-06.R41/R44).** On 2026-12-24 the operator
  waived the desktop, SSH and signed-in provider rows for publishing v0.31.0 only. On 2026-12-26
  the operator resolved the same rows by waiver for v0.32.0 only, on x64 and ARM64. Those rows
  remain owed and unverified. The Mac row passed.
  On 2026-12-30 the operator renewed the waiver for the desktop, SSH and signed-in provider rows
  on x64 and ARM64 separately for v0.33.0 and v0.34.0. Each waiver covers that version only.
  These checks remain owed and unverified.
  ARM64 packaged install, adapter and provider start-up, full-text search, a headless dashboard and the fake-provider journey passed on disposable 24.04 and 26.04
  machines on 2026-12-24.
  - **Hosted run: passed 2026-12-26** on the published v0.32.0 archives in the
    [tagged run](https://github.com/AsaphNoam/Chuck/actions/runs/51963389412).
    Ubuntu 24.04 and 26.04 on x64 and ARM64 each installed the uploaded archive and completed the
    fake-provider journey. The Mac archive was assembled and installed fresh, and the complete
    asset set passed its check before publication.
  - **Desktop, one row per CPU.** On an Ubuntu desktop, run the README command, confirm the default
    browser opens and complete first-run setup. **x64:** owed. **ARM64:** owed.
  - **SSH, one row per CPU.** Install in an SSH session and reach the dashboard through the printed
    forward from a browser on another OS. **x64:** owed. **ARM64:** owed.
  - **Signed-in providers (A18, TS-06.R31).** One receipt per row, with both providers used on
    each CPU: sign-in and R31's whole smoke journey (fresh chat, native resume, model and effort,
    one approval and denial, cancellation, Steer where supported, a role or skill, an MCP action).
    **Claude Installed:** owed. **Codex Installed:** owed. TS-06.R51 replaces bundle rows.
  - **Mac, after publication: passed 2026-12-26.** On an Apple-silicon Mac, published v0.32.0
    installed over v0.31.0, rolled back, then updated forward, in isolated roots.
    [Evidence](../archive/state/RELEASE-v0.32.0-notes.md#publication).

- **TS-06.R31/R51 / FS-09.A40/A42/A70–A72 / FS-10.A25:** current installed provider
  smoke, plus update → Refresh → model and missing → external install → retry → override journeys.
  Claude Installed fresh launch passed 2026-10-05; the broader credentialed matrix is owed.
- **TS-06.R26/R32:** credentialed Codex 2.1.1 receipt for FS-03.A41/A42 and FS-01.A20.
- **TS-06.R32:** two-point Claude/Codex smoke on ACP 0.85.1/2.1.1 and Codex 0.159.3, one notice,
  Steer during a running command, and refused model switch where policy allows. Automated assembly,
  fake-runtime, release-CI assembly, and native-provider proofs passed; live receipts are owed.

## v0.35.0 publication exceptions

The operator explicitly renewed the v0.34 Android SKILL-PICK-IME-1, Ubuntu desktop,
SSH and signed-in provider rows on x64/ARM64, and Side Chat signed-in packaged
Claude/Codex and physical paired-phone waivers for v0.35.0 only. All remain
unverified and owed. Architectural review is separately waived for v0.35.0 only;
this does not establish architectural acceptance or waive other checks.
