# FS-10 — Installation, setup & updates

**Status:** Partial
**Code:** `scripts/release/`, `internal/release/`, `internal/cli/`, `.github/workflows/release.yml`, `README.md` · **Journeys:** J1, J2
**Absorbed:** The regular Chuck installer idea from `docs/ideas.md`.

## 1. Purpose

Chuck's MVP release path lets a friend install and run Chuck on an Apple-silicon Mac without
cloning this repository, compiling Go, installing Node/npm, or globally installing ACP adapters. It
also makes the first provider sign-in and later upgrades clear without taking ownership of the
person's provider credentials or Chuck configuration.

## 2. Behavior

- **R1** — The MVP release installer supports **macOS arm64 only**; R30 adds Ubuntu. It detects another
  operating system or architecture before downloading or changing an installation and explains that
  only an Apple-silicon Mac is currently supported. It requires only standard macOS command-line
  tools documented by the installer; a source checkout, Go, Node, npm, Homebrew, and administrator
  privileges are not prerequisites.
- **R2** — A documented GitHub Releases installer installs a selected release, or the
  current release when no version is selected. It clearly reports the installed version and the
  command that starts Chuck. Re-running it for the same version is safe and does not duplicate
  the installation or overwrite Chuck user state. Each documented command sequence works when it
  starts from a freshly downloaded installer without execute permission, and still takes the shared
  install lock (R13). A piped run removes its temporary copy of the installer on every exit.
- **R3** — The release contains a self-contained private runtime: the Chuck binary,
  a compatible Node runtime, and the reviewed official Claude and Codex ACP adapter packages. The
  `chuck` command finds these private components itself; it does not require or alter global
  Node/npm packages, global `claude-agent-acp`/`codex-acp` commands, or the user's shell PATH beyond
  the one Chuck command shim.
- **R4** — Installation files live separately from Chuck's configuration, sessions,
  and credentials. Installing, updating, rolling back, or uninstalling the application runtime never
  overwrites `$CHUCK_HOME` (normally `~/.chuck`) or provider-owned configuration. A person
  can keep using a source build independently of the release installation.
- **R5 — superseded 2026-10-03 by R21/R23:** Described checking the default Claude backend's
  readiness and offering the *bundled* provider sign-in flow by default. Backend selection now
  defaults to Installed (R23); an interactive fresh install checks the selected backend's readiness
  and offers that target's guided sign-in under R21, falling back to the bundled flow only when the
  person explicitly selects Bundle. `chuck auth claude`/`chuck auth codex` remain the same
  guided flow later, and declining/cancelling/failing sign-in still leaves a working installation
  that routes the person to the dashboard/onboarding or the same command, printing no credentials.
- **R6** — At the end of an interactive install, Chuck starts the dashboard in the
  background and opens the loopback dashboard in the default browser. `--no-start` and
  non-interactive installation suppress that action. If startup fails, the installer reports that
  installation succeeded, gives the exact start command and log location, and does not claim the
  dashboard opened.
- **R7** — Updates are explicit. Chuck never checks for, downloads, or applies an
  update in the background. `chuck update` reports the available release and asks before
  installing it; `--yes` permits non-interactive use, `--check` only reports availability, and
  `--rollback` explicitly returns to the immediately preceding installed release. Updating keeps the
  prior runtime usable until activation succeeds. A dashboard already running from the old release
  continues until the person explicitly restarts it.
- **R8** — An interrupted, corrupt, incompatible, or insufficiently verified release
  download leaves the selected current runtime and all user data intact. The installer/update command
  explains whether it failed before download, verification, unpacking, activation, provider sign-in,
  or dashboard startup, with one next action.
- **R9** — MVP release artifacts are distributed through GitHub Releases with published
  SHA-256 checksums. They are deliberately neither code-signed nor notarized. Documentation warns
  that macOS may require the person to approve an unidentified developer on first open; Chuck
  never attempts to bypass Gatekeeper or asks for an administrator password.

- **R15 — The installed product is Chuck.** The release installs the `chuck`
  command into a Chuck-named install tree (`~/Library/Application Support/Chuck` by default,
  `$CHUCK_APP_ROOT` to override), publishes `chuck-<version>-<target>.tar.gz`, and names its
  manifest component `chuck`. `agentdeck` is not installed, aliased, or kept on PATH; a person
  who typed it gets their shell's ordinary command-not-found. Everything R1–R14 promises about
  fresh install, private runtime, provider sign-in, explicit update and rollback holds unchanged
  under the new name.
- **R16 — retired 2026-10-03:** Legacy-install detection replaced by supervised cutover R25.
- **R17 — retired 2026-10-03:** Automatic home migration replaced by R25–R26.
- **R18 — retired 2026-10-03:** Automatic migration refusal machinery is no longer required.
- **R19 — retired 2026-10-03:** Legacy home-variable exception removed by R26.

- **R25 — retired 2026-11-22:** The sole operator's supervised cutover completed 2026-10-07; its
  guide was removed. No legacy-install detector, migration command or bridge is shipped.
- **R26** — Chuck resolves only `$CHUCK_HOME`, default `~/.chuck`, and otherwise uses
  ordinary fresh-home startup. It does not inspect, move, merge or repair an AgentDeck home.
  Every product-defined/injected variable becomes `CHUCK_*`, including home, app root, hooks,
  agent identity, interface, skill/resources, logging, provider/login overrides and installer
  variables; no `AGENTDECK_*` input is honored.

- **R20 — retired 2026-10-03:** Installed-only setup replaced by explicit-bundle alternative R23.
- **R21** — `chuck auth claude|codex|antigravity` delegates to the same selected
  provider selection used by the matching backend/default model. Optional `--backend <id>` and
  `--model <id>` select a configured target; a provider/type mismatch or ambiguous backend requires
  correction rather than guessing. The command identifies its target/executable before interactive
  login, inherits that target's provider environment and writes no credentials itself. A missing CLI
  offers install guidance rather than starting login. Dashboard/onboarding still never run login:
  Settings shows the target-specific command and its backend card's Refresh provider, which re-probes
  a saved backend/model without opening a login flow. First chat and Settings expose **Check again**
  for Antigravity. The terminal command selects supported Google sign-in tooling under TS-04.R130.
  Fresh installation without a backend catalog
  uses ambient provider selection without creating or rewriting configuration.
- **R22 — retired 2026-10-03:** Installed-only update ownership replaced by two-source R24.
- **R23** — Packaged Chuck supplies one managed Claude provider and one managed
  Codex provider with its tested adapters/SDKs/Node, but backend selection defaults to Installed
  (FS-09.R75). Without an installed CLI, the dashboard still opens and offers official provider
  installation instructions or the backend's explicit Bundle choice; never select it automatically.
  Source builds without a managed bundle explain its unavailability. R27 replaces interactive
  installer sign-in with dashboard setup; explicit sign-in uses the selected executable under R21.
  This supersedes R5/A3's implicit bundled sign-in and qualifies R1/R3:
  a separately installed provider is not necessary if the user explicitly selects Bundle. No provider
  installer or independent bundle updater runs automatically.
- **R24** — Installed providers update through their own installer/package manager;
  bundled providers update only with Chuck releases. An application update changes its managed
  stack but preserves each backend's mode and saved overrides; it never updates the user's CLI or
  automatically reverts Installed to Bundle. A running dashboard keeps its own release's bundle;
  restarting into the new application release makes that release's bundle available for subsequent
  starts. Old immutable release directories may remain for application rollback, not a provider
  version picker. Neither changing mode nor rolling back Chuck migrates/downgrades native
  sessions. Rollback to a pre-policy binary restores that binary's old selection behavior and must
  be disclosed. Existing configs lacking mode adopt Installed without rewriting user state.

- **R27** `(implemented 2026-11-24)` — The interactive installer opens Chuck directly after successful fresh
  installation under R6. First provider setup happens in the dashboard under FS-04.R62–R64. The
  installer does not stop for a Claude-only readiness or sign-in prompt. The existing explicit
  `chuck auth` commands remain available. Non-interactive and `--no-start` installs keep R6's
  startup behavior. This replaces the interactive installer sign-in path in R23.

- **R28 (planned)** — From a pre-feature installation, use the supporting Chuck release's documented
  installer for the first upgrade into the release layout that supports Bundled Antigravity. The
  predecessor's updater refuses that archive before changing either pointer. The release's install
  instructions identify the one-time installer step. Afterward `chuck update` and
  `chuck update --rollback` keep their existing options and use the same stable command even when
  `chuck --version` and the dashboard are running from the predecessor. Rollback into that release
  discloses its Installed behavior (FS-09.R101). Use this application rollback path for downgrades in
  the same root. A standalone legacy installer requires a separate application root.
  Application rollback preserves the Chuck home and its database version. After an upgrade
  applies migrations newer than v0.29.0 supports, the v0.29.0 executable can still be selected
  but its dashboard cannot open that home. Document how to return to a compatible release using
  the stable update command.
- **R29 (planned)** — An update, reinstall or rollback refuses an unverified destination or conflicting
  same-version directory before changing either selection pointer. If an earlier transition was
  interrupted and still has pending recovery, settle and report its effective selection before
  attempting another one. Retrying during recovery settles the pending rollback without reversing
  it. After a lost result, `chuck update --check` reports the active release and whether recovery
  is pending. For missing update tooling, direct the operator to the supporting installer.
  If recorded selection and installed
  identities cannot be reconciled, report the specific recovery failure and offer installation
  in a separate application root while preserving the affected installation. Preserve user
  state and the release root of any running dashboard throughout.

### Ubuntu release

- **R30** — Extend R1 and A6 to Ubuntu 24.04 and 26.04 LTS on both x64
  (AMD64) and ARM64, desktop and headless. Keep Apple-silicon installation and updates
  compatible. Publish one documented per-user shell installation flow for the latest
  or a selected release. State supported hosts,
  prerequisites by task and the limits of unsigned checksums. Require no administrator access,
  checkout, compiler, global Node, npm or adapters. Reject unsupported OS or CPU combinations
  before downloading a runtime or changing an installation. If that version lacks a matching
  release, explain how to select a supported version. Never substitute another target.
- **R31** — Apply R2–R4, R6, R12–R14 and R27 on Ubuntu with these adjustments.
  Offer a single Bash PATH entry only with interactive consent when needed. Otherwise print
  the absolute command when PATH setup is needed. Preserve unrelated commands and source
  installations. Report the installed version, dashboard status and next action separately.
  Identify an already running dashboard and explain when to restart. If readiness cannot
  be confirmed, give retry and log guidance without opening a potentially unrelated service.
  If the dashboard starts without a usable desktop browser, print its loopback URL and
  explain how to reach it through local SSH forwarding. Never widen the listener. Piped,
  non-interactive and `--no-start` installs print the start command and skip browser launch,
  dashboard startup, prompts and profile changes.
- **R32** — Apply R11, R21 and R23–R24 to Ubuntu Claude and Codex. Default to
  Installed, offer each private bundle explicitly and delegate sign-in to the selected CLI.
  A missing provider or cancelled login leaves the dashboard usable for setup. Keep existing
  chat, coordination, worktrees, files, archive search and operator CLI behavior. Agents and
  API clients use the same contracts and see available host and provider capabilities.
  Keep embedded terminals for supported backends and offer tmux when detected. Omit iTerm2,
  Finder actions and Mac keep-awake controls. On Ubuntu, FS-04.R42 uses editable paths
  including `~` without the Mac Browse action. Retain explicit project confirmation and
  validation. No change to phone access policy or provider permissions.
- **R33** — Apply R7–R10, R13–R14, R24, R26 and R29 to Ubuntu releases.
  Use R15's command identity with the following Ubuntu application location.
  Install privately under `~/.local/share/chuck` by default, separate from `$CHUCK_HOME`
  (default `~/.chuck`). Never overwrite configuration, sessions, tasks, credentials or
  repositories during install, reinstall, update, rollback or runtime removal. Check and
  install updates only on request for this host. Keep a running dashboard and agents on
  their existing release until explicitly restarted. Rollback selects the previous verified
  application without downgrading data. Explain how to return to a compatible release if
  the older dashboard cannot open the home. With no previous release, refuse rollback
  without changing the installation.

### Ubuntu on Windows Subsystem for Linux

- **R34** — Extend the Ubuntu release in R30–R33 to Windows 11 with WSL 2
  running Ubuntu 24.04 or 26.04 LTS on x64 or ARM64. Separate one-time Windows setup
  from Chuck installation. Show how to identify the distribution and WSL generation,
  where administrator access and a restart may be required, and which commands run
  in PowerShell and which run in Ubuntu. Existing WSL 2 users can skip that setup.
  Install, start, stop, check, update and roll back Chuck as the same Ubuntu user in
  the selected distribution. Chuck never installs or reconfigures WSL itself.
- **R35** — For an interactive WSL installation that starts Chuck, show
  the verified dashboard's loopback URL with the actual port for the Windows browser.
  Manual opening is sufficient. Replace R31's SSH suggestion with local Windows guidance.
  Distinguish readiness inside Ubuntu from successful access on Windows. For failed
  access, guide the user through checking the selected distribution, dashboard and port,
  including a Windows-side port conflict. Never widen the listener, change firewall rules
  or direct users to bypass local access checks. Keep R31's no-start and scripted behavior.
- **R36** — The existing Ubuntu dashboard, agent capabilities, operator CLI and
  API operate in that Linux environment. Use Linux paths for projects, worktrees and
  attachments saved by Chuck. Recommend a project under the Ubuntu home. Explain how to
  recognize a Windows path and enter the corresponding Linux path without silently
  translating, copying or moving a repository. Use the Ubuntu installation and Chuck
  home from R33. Provider selection and sign-in apply inside Ubuntu. Never import
  Windows credentials, settings or sessions automatically. Explain that removing the
  distribution can delete all data held there.
- **R37** — Closing the browser leaves the dashboard and agents running while
  the host remains active. Document that stopping the distribution or restarting Windows
  interrupts live work. Show how to restart Chuck in the same distribution and reopen
  the dashboard. Preserve committed history and apply FS-01.R20–R21 reconciliation and
  existing task recovery rules. Never present interrupted processes as still connected
  or automatically resubmit prompts because WSL restarted. No Windows service or
  automatic launch at sign-in. A stale dashboard record must never cause Chuck to
  signal an unrelated process or send commands to another dashboard. When ownership
  is uncertain, report the problem and how to verify the host before retrying.

### Installed provider packaging

- **R41 (planned)** — All release targets retain private Node, adapters and required SDK
  libraries. Ship no Claude Code, Codex or Antigravity CLI or provider-only helpers, including
  transitive copies. Install, open the dashboard, update and roll back Chuck independently of
  provider installation. Never download a provider on demand or delete past releases as part of
  this change. Document the one-time upgrade via the new installer because older updaters
  require provider files. Resume normal update and rollback through the stable command afterward.
  Explain independent CLI installation, updates and potential native session incompatibility.
  FS-09.R102–R105 replace bundle choices and source-specific rollback guidance throughout
  R23–R24 and R27–R37.

## 3. States & transitions

- **R10** — A release runtime is either absent, staged, current, previous, or retained.
  Only a fully downloaded and checksum-verified staged runtime can become current. Switching current
  records the old current runtime as previous; rollback switches only between those two known-good
  installed runtimes. Failed staging leaves the current/previous relationship unchanged.
- **R11** — Provider readiness is independent of application installation: `ready`,
  `sign-in needed`, `sign-in cancelled`, and `sign-in failed` are actionable outcomes, not install
  failures. The existing onboarding gate remains the authority for whether a first agent can launch
  (FS-04.R16–R24 and FS-09.R30).

## 4. Edge cases & errors

- **R12** — If no suitable writable command location is already on PATH, the interactive
  installer asks before adding one idempotent Chuck-owned PATH entry to the user's zsh startup
  file. Refusal keeps the install valid and prints the absolute command path; it does not edit a
  shell profile silently. Non-interactive installation never edits shell profiles.
- **R13** — If another installation/update is active, a second one exits without
  changing the selected runtime. A failed update never stops a running dashboard, deletes an older
  runtime, or makes `chuck` resolve to a partial directory.
- **R14** — A missing network connection, unavailable GitHub release, unsupported
  provider login flow, or unavailable browser is reported separately from integrity failures. The
  command gives a retryable action and retains the working installation where one exists.
  When GitHub denies the latest-release lookup with HTTP 403 or 429 and reports zero remaining
  requests, the installer and updater identify exhausted API quota. They give a future reset time
  in UTC when GitHub supplies a valid one, and advise retrying later otherwise. Other denials
  report their HTTP status and a retry action. The installer also offers `--version` with a
  link to published releases. Keep the error response body private.

## 5. Acceptance criteria

- **A1** — On a clean macOS arm64 home with no Go, Node, npm, or global ACP adapter on
  PATH, the documented release installer produces a runnable `chuck --version` and dashboard.
  *Verified:* automated fresh-home installer integration test plus manual J1 release-install run.
- **A2** — The installed command resolves its Node runtime and both official ACP adapter
  entry points from the selected private runtime, without changing global package locations or
  requiring them on PATH. *Verified:* release-layout/wrapper integration tests.
- **A3 — superseded 2026-10-03 by A10–A12:** Described verifying default *bundled*-provider
  sign-in. R27 now opens dashboard setup directly; explicit sign-in for the selected
  (Installed-default) backend remains available under R21/R23.
  *Verified:* fake-provider command tests and manual J2 credential branches; successful real-provider
  sign-in is credential-gated. Current coverage: A10–A12 below.
- **A4** — A successful explicit update activates the new version without modifying
  `$CHUCK_HOME`; a simulated download/checksum/unpack interruption preserves the previous
  command; `chuck update --rollback` restores it. *Verified:* installer/update integration tests.
- **A5** — `--no-start` and non-interactive installation neither launch a dashboard nor
  edit a shell profile, including after the installer re-executes under its operation lock;
  interactive installation starts and opens the dashboard only after the runtime activates.
  *Verified:* CLI integration tests (including a pseudo-terminal lock-re-exec test) and manual J1 run.
- **A6** — The release page and install documentation state the macOS-arm64 limit,
  checksum verification, no-signing/no-notarization choice, Gatekeeper approval possibility, provider
  sign-in requirement, and explicit update/rollback commands. *Verified:* release-documentation
  review against this specification.

- **A7** (R15, R26) — A fresh install on a clean macOS arm64 home produces a runnable
  `chuck --version` and dashboard, installs nothing named `agentdeck` on PATH or in the install
  tree, and the launched agent environment contains only `CHUCK_*` product variables. *Verified:*
  fresh-home installer integration test extended to assert the absent old command, plus a
  launch-environment test asserting no `AGENTDECK_` prefix is injected.
- **A8 — retired 2026-10-03:** General migration matrix replaced by bounded A13–A14.
- **A9 — retired 2026-10-03:** Cutover documentation is covered by A14.
- **A13** (R26) — With a populated old home and `AGENTDECK_HOME` set, startup uses
  only the chosen Chuck home and leaves the old home untouched; an absent Chuck home seeds normally.
  *Verify by* focused home-resolution/startup tests, not a migration failure matrix.
- **A14 — retired 2026-11-22:** R25 retired after the operator's cutover completed.

- **A10** `(planned)` (R21, R23–R24) — A fresh install with no installed provider produces a working dashboard,
  truthful provider-install/explicit-Bundle guidance and no automatic native-provider spawn; with a user CLI it uses that
  CLI despite bundle copies until Bundle is selected. Install/login cancellation is non-destructive. *Verify by*
  release-layout/installer/onboarding fixtures and a focused rendered missing-provider journey.
- **A11** `(planned)` (R21) — Default, sole-provider, ambiguous, explicit backend/model and
  missing-catalog auth selection follow TS-04.R71; login/status/launch child markers and provider
  homes agree, and unsupported status remains skipped. *Verify by* CLI/readiness integration tests
  and the authorized real-provider check in FS-09.A42.
- **A12** `(planned)` (R24) — Upgrading an existing mode-less config from the bundled-default release uses a fake external
  provider on the next process; a missing provider blocks only its launch; explicit modes, overrides and
  user data survive update/rollback unchanged. Old immutable release directories are not patched.
  *Verify by* installed-version transition tests and documentation review that distinguishes
  application rollback from provider/session rollback and pre-policy selection behavior.

- **A15** `(planned)` (R27, FS-04.A41) — On a fresh interactive install with only Codex signed in,
  the installer opens the dashboard without a Claude sign-in prompt. Start a Codex chat directly
  from first-run setup. *Verify:* release installer fixture and packaged onboarding journey.

- **A16 (planned)** (R28–R29, TS-06.R38–R39) — In disposable roots, install the actual `v0.29.0`
  Chuck code (`79bd249a`) with dummy release components. Through its generated stable command,
  prove that `update --yes` refuses a supporting dummy archive and the supporting installer can
  activate it. Downgrade and verify the predecessor runs ordinary commands. From that same
  stable command, prove a verified return, refusal of an altered retained destination and
  refusal of conflicting same-version reuse, with both pointers preserved on each refusal.
  Interrupt downgrade after `current` changes. From the predecessor state retry and observe
  recovery of the exact then-effective pair without a second move. Exercise the installer
  recovery path too. Compare raw pointers, executable identities and user-data sentinels using
  an independent oracle. On a home migrated beyond v0.29.0's support, verify the tagged dashboard
  refuses startup, application rollback preserves the catalog and database, and the stable
  command can return to the supporting release. Use no vendor executables, credentials,
  production downloads or live installations.

- **A17 (planned)** (R30–R31) — Run the published instructions in clean homes on each
  supported Ubuntu version and CPU without development tools. Verify the command and version
  from a fresh shell, consent and refusal, repeat install, selected version, piped install and
  no-start modes. Check unsupported hosts, missing artifacts, conflicting commands and
  missing prerequisites leave existing installs intact. Verify browser launch on desktop,
  then reach a headless dashboard via the printed instructions with only a loopback bind.
  *Verify by* installer integration tests, release documentation review, a desktop walkthrough
  and a headless SSH session. Repeat the existing macOS install and update checks.
- **A18 (planned)** (R32) — On Ubuntu, add a project by path, test invalid input and
  cancellation, then launch, stop and resume chat. Exercise installed and explicitly bundled
  Claude and Codex, absent CLI and cancelled login. Confirm file editing, searchable history,
  messaging, a dependent task, a pipeline and a Git worktree. Check CLI and dashboard agree
  with API capabilities, exercise an embedded terminal and check absent desktop actions.
  *Verify by* packaged integration tests, rendered journeys and separate authorized provider
  sign-in and chat checks for both providers.
- **A19 (planned)** (R33) — In disposable Ubuntu homes, update and roll back between
  packaged versions with a live dashboard. Compare version output, running process identity,
  selected provider and user data before and after restart. Exercise check-only, concurrent
  writers, corrupt and wrong-target downloads, interruption and retry, missing previous
  release and incompatible data recovery. *Verify by* release integration tests using
  independently recorded versions, checksums and data sentinels.

- **A20 (planned)** (R34–R35) — Follow the Windows instructions from fresh and existing
  WSL 2 setups. Confirm the selected distribution and CPU, run the Ubuntu installer,
  reach the dashboard in a Windows browser on default and custom ports, then check
  non-interactive setup, update and rollback. Exercise an occupied Windows port and
  unavailable forwarding without exposing Chuck or losing the installation. *Verify by*
  packaged tests and Windows 11 walkthroughs on both CPUs and both Ubuntu releases.
- **A21 (planned)** (R36–R37) — With a disposable distribution and a Linux-home repository,
  configure a provider, start chat, approve a tool, edit a file and run a task. Check
  terminal input and live updates from Windows, close and reopen the browser, then
  terminate only that test distribution mid-turn. Restart and compare API and dashboard
  status, history and task ownership. Verify no duplicated prompt, ghost process or
  unexpected Windows provider change. Exercise a reused dashboard PID and a second
  distribution using a different port. *Verify by* lifecycle fixtures, a Windows browser
  walkthrough and separately authorized provider sign-in and chat checks.

- **A25 (planned)** (R41) — Inspect every published target's candidate archive and record
  download and expanded sizes. Verify required adapters load with no provider installed,
  dashboard opens and setup gives install guidance. Test installing an external CLI and
  rechecking, application update and rollback without modifying the CLI or requiring global
  Node. Verify refusal by the preceding updater leaves its selection intact, then installer
  upgrade, rollback and forward update. Interrupt a predecessor transaction and confirm a
  recovery-only exit with the effective pair, then successful explicit retry.
  Replace bundle-specific installer acceptance with
  these checks and FS-09.A70–A72.

## 6. Deviations & open decisions

- R15 and R26 shipped 2026-10-04 with the rename; A7 and A13 are covered by the installer and
  home-resolution tests plus the release workflow's old-name check. R25 and A14 were retired
  2026-11-22: the operator's cutover completed 2026-10-07 and the cutover guide was removed.

- R21 and R23–R24 shipped 2026-10-04: backend selection defaults to Installed, Bundle is an explicit
  choice, `chuck auth claude|codex` delegates to the selected target, and Settings/onboarding
  offer Refresh provider / Validate & Continue respectively rather than running login. R5 and A3 are
  superseded. Automated fixtures cover the implemented behavior, but A10–A12 stay planned until the
  rendered journeys and the authorized credentialed provider runs (TS-06.R31) are recorded.

- R30–R33 were implemented 2026-12-24 and ship with the next published release. A17–A19 stay
  planned until hosted runs on both CPUs, a desktop walkthrough and the authorized provider runs
  are recorded ([acceptance gates](../../features/ACCEPTANCE-GATES.md#ubuntu-lts-releases)).
- R34–R37 are implemented. A20–A21 remain planned until the
  [Windows walkthroughs](../../features/ACCEPTANCE-GATES.md#wsl-2) are recorded.
  The WSL extension (TS-06.R45–R47, TS-01.R55) excludes
  WSL 1, Windows 10, native Windows execution, a Windows installer
  or launcher, and certification of Windows-mounted storage such as `/mnt/c`.
- The Ubuntu release (R30–R33, A17–A19, TS-06.R40–R44) excludes
  other Linux distributions, WSL certification, Windows, native Linux desktop
  integrations, distro packages and bundled Antigravity.
- The shipped MVP intentionally excludes Intel macOS, Windows, Homebrew, signing, notarization,
  auto-updates, launch-at-login, global adapter installation, and automatic migration of a source
  installation. Each is a future product decision, not an implied compatibility promise.
- A GitHub Release checksum detects accidental corruption and many delivery mistakes, but because
  this MVP has no signing/notarization it does not independently prove publisher identity. The
  distribution trust boundary is explicit in TS-05.R12.

## 7. Traceability

- WSL 2 (R34–R37): [operator guide](../../wsl.md), `internal/wsl/`,
  `internal/cli/{wsl,dashboard_owner}_linux_test.go`, `internal/backend/providerexec/wsl_test.go`
  and `internal/runtime/wsl_linux_test.go`.

- Existing first-run/config authority: FS-04.R14–R24; provider adapter and credential behavior:
  FS-09.R24–R30 and TS-04.R13.
- Release assembly, private runtime, installer/update transaction, and verification: TS-06.R13–R21.
- Release-file integrity, credential handling, and macOS trust boundary: TS-05.R12.
- Release transaction/layout: `internal/release/`; bootstrap and assembly:
  `scripts/release/{install,assemble}.sh`; command UX: `internal/cli/{release,update,auth}.go`.
- Regression coverage: `internal/release/{archive,install,wrapper}_test.go`; release CLI and
  fresh-home bootstrap coverage: `internal/cli/{release,update,auth,installer}_test.go`; release
  publication: `.github/workflows/release.yml`; product documentation: `README.md`.
- Ubuntu (R30–R33): `internal/release/{target,destination,assets}.go`, `internal/hostbrowser/`,
  `internal/cli/release_launch.go`, `internal/server/host.go` and `ui/src/lib/host.ts`; the
  real-binary journeys are `internal/cli/{installer,installer_recovery}_linux_test.go` and packaged
  checks are `scripts/release/{check-runtime,verify-ubuntu}.sh` with `test-packaged-journey.mjs`.
- Rename identity and supervised cutover (R15, R25–R26): TS-06.R24, TS-02.R40.
