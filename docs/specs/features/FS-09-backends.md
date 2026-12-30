# FS-09 — Backends and model catalog

**Status:** Partial
**Code:** `internal/backend/`, `internal/config/{types,seed,validate}.go`, `internal/server/{config_handlers,terminal,launch,resume,switch}.go`, `ui/src/features/{settings,onboarding,launch}/` · **Journeys:** J2, J7, J9
**Absorbed:** [`agent-dashboard-prd.md`](../../archive/agent-dashboard-prd.md) F6 and the [phase archive manifest](../../archive/phases/README.md)

## 1. Purpose

Chuck supervises agent CLIs through named backend definitions. A backend selects one of four
ACP adapter types, owns a model catalog and defaults, may supply environment settings, and declares
the capability boundary Chuck can honestly offer. This spec covers backend/model configuration,
credential feedback, launch behavior and the shipped Claude, Codex, OpenCode and Antigravity matrix.
Configuration-source federation for Claude/Codex is FS-08.

## 2. Behavior

### Catalog and configuration

- **R1** — `backends.json` version 2 is a map of user-chosen backend ids to
  `{name,type,default,default_model,models,env}`. Each model is
  `{name,model,env}`; the map key is Chuck's selectable model id and `model` is the provider/CLI
  model string sent at launch.
- **R2** — The only valid backend types are `claude-acp`, `codex-acp`, `opencode-acp`, and the
  opt-in `antigravity-acp` (R87). Unknown types, including the removed `openhands-acp` (R86),
  are rejected on `PUT /api/backends` with a field-level `unknown_backend_type` error before they
  can reach launch.
- **R3** — A non-empty catalog has exactly one default backend. More than one is invalid; when none
  is marked, the lexicographically first backend id is promoted. Every backend has at least one
  model and a valid default model; an omitted default model is similarly promoted to the
  lexicographically first model id.
- **R4** — Every model's provider string is non-empty. Backend-level environment entries apply to
  all its models and model-level entries override the same keys. Saved configuration affects future
  launches; a running or frozen archived session is not hot-mutated.
- **R5** — A fresh home seeds three definitions without overwriting existing user files:
  `claude` (`claude-acp`, default), `codex` (`codex-acp`), and `opencode` (`opencode-acp`).
  OpenCode's seeded model is provider-qualified.
- **R6** — Settings can add/remove/edit backend definitions and models, select defaults, choose every
  valid type, and edit backend/model environment values. Onboarding offers the seeded types while
  merge-preserving the rest of the seeded catalog.
- **R7** — New Agent lists configured backends and models, defaults to the configured default
  backend/model, and resets the selected model to that backend's default when the backend changes.
  The launch API rejects an unknown backend or model instead of guessing.
- **R28** — A `codex-acp` backend may set `autosync_models: true`. On dashboard startup (after
  seeding), Chuck reads the Codex CLI's local model cache
  (`${CODEX_HOME:-~/.codex}/models_cache.json`) and **adds** every user-visible model
  (`visibility:"list"`) not already present to that backend's `models` map, keyed by the Codex model
  slug, with the slug as the provider string and the catalog `display_name` as the label. Sync is
  **add-only**: it never edits or removes an existing model entry, never changes `default_model`, and
  writes nothing when it finds nothing new. A missing, unreadable, or unparseable cache is a
  non-fatal skip that never blocks startup or mutates the catalog. Backends without the flag, and
  every non-`codex-acp` type, are untouched. This requirement remains Codex-specific;
  configured-model discovery for Claude is R45.
- **R35** — A model entry may declare optional **effort capability**: `efforts`, a
  non-empty array of distinct non-empty provider effort-level strings, and `default_effort`, which
  must be one of them. Both are optional. A model that declares no `efforts` has no effort
  capability and Chuck offers no effort choice for it anywhere. Chuck defines no effort
  vocabulary of its own: a level is whatever string the provider accepts, so Codex's `ultra` and
  Claude's `max` coexist without translation or cross-provider normalization. `PUT /api/backends`
  rejects a blank or duplicated level, a `default_effort` outside `efforts`, and a `default_effort`
  on a model declaring no `efforts`, using the shared field-error envelope and without partially
  persisting the document.
- **R36** — A model's provider `model` string must not carry a bracketed effort suffix
  (`slug[level]`). `PUT /api/backends` rejects one with a field-level error naming `efforts` as the
  supported way to express a level, so a model's effort has exactly one source. This rejects a
  previously undocumented Codex-only encoding; a person holding such a catalog moves the level into
  `efforts` on their next save.
- **R37** — `GET /api/backends` reports each model's `efforts` and `default_effort`. New
  Agent shows an effort control only for a model that declares `efforts`, offers exactly those
  levels, preselects `default_effort` when present, and resets the selection when the backend or
  model changes — the same rule R7 applies to the model itself. Settings can add, remove, and
  reorder a model's levels and choose its default effort.
- **R38** — A `codex-acp` backend with `autosync_models` (R28) also fills a synced
  model's `efforts` and `default_effort` from the local cache's `supported_reasoning_levels[].effort`
  and `default_reasoning_level`. This stays add-only under R28's rules: it never edits an existing
  model entry, including one that already declares effort fields, and a cache without reasoning
  levels simply contributes none. Claude's configured-model sync in R45 does not discover
  effort capability, so Claude effort levels remain hand-declared.
- **R45** — A `claude-acp` backend may also set `autosync_models: true`. On dashboard
  startup after seeding, Chuck reads only the user-level `~/.claude/settings.json` and collects
  model selectors from `model`, every string entry in `availableModels`, and every string entry in
  the `fallbackModel` array (also tolerating the older singular string shape). Each distinct,
  non-empty selector that passes the existing model-string validation and is not already represented
  by either a model-map key or an existing entry's provider `model` string is added to that backend's
  global `models` map, keyed by and carrying the exact selector. The four family aliases use the
  labels **Claude Fable**, **Claude Opus**, **Claude Sonnet**, and **Claude Haiku**; any other selector
  uses itself as its label because the settings file carries no display metadata. Sync is add-only:
  it never edits or removes an existing entry, changes `default_model`, or writes when it finds
  nothing new. A missing, unreadable, malformed, or shape-invalid settings file is a non-fatal skip
  that never blocks startup or partially mutates the catalog. A disabled flag and every backend type
  other than `claude-acp` are untouched by this Claude source. Settings offers the same flag for
  Claude and explains that it imports configured user-level models at the next dashboard start.
- **R46** — A fresh home seeds the Claude backend with the portable provider aliases
  `fable`, `opus`, `sonnet`, and `haiku`, keyed by those same values and labelled **Claude Fable**,
  **Claude Opus**, **Claude Sonnet**, and **Claude Haiku**. `sonnet` remains the Claude default.
  Each alias declares the starter effort list `low`, `medium`, `high`, `xhigh`, and `max`, with
  `medium` as its default. This declaration does not guarantee that every concrete model or
  provider supports every listed level.
  These aliases intentionally resolve through the installed Claude/provider and may point to
  different concrete versions over time; the catalog does not claim a fixed version or account
  entitlement. This planned behavior supersedes only the Claude portion of R33 when shipped. As in
  R33, seeding never rewrites a pre-existing `backends.json`, adds missing aliases to an existing
  catalog, or changes an existing default.

- **R47** — Connecting a Claude/Codex native configuration through the normal
  one-click federation action enables `autosync_models` only on that target backend and immediately
  runs its existing provider-specific, add-only import. Codex imports only locally cached
  user-visible (`visibility:"list"`) entries and their declared effort metadata under R28/R38; Claude
  imports only valid explicit selectors from the user-level settings in R45, without inferring
  effort. Neither result claims provider support, account entitlement, availability, or a successful
  future launch. A missing or malformed local provider catalog remains a non-blocking zero-model
  result exactly as R28/R45 define: the source may still connect and its valid starter model remains.
  The merge reads the locked authoritative catalog snapshot and changes only the connected backend;
  it never invokes whole-catalog startup sync, touches another opted-in backend, overwrites an
  existing entry, or changes a default. The ordinary Settings control can later turn continuing sync
  off. TS-07.R17 owns the accepted best-effort residue when catalog persistence precedes binding.

- **R59 — retired 2026-10-04:** The exact Codex cache-version import gate and New Agent mismatch
  warning were removed by R71.

- **R50** — A model entry may declare optional **fast-mode capability**:
  `fast`, a boolean. Absent or `false` means the model has no fast-mode capability and Chuck
  offers no fast-mode choice for it anywhere, exactly as a model declaring no `efforts` gets no
  effort choice under R35. Fast mode is a single on/off speed setting, not a level: Chuck
  declares no speed vocabulary and there is no per-model default, because the providers describe
  fast mode as trading increased usage for speed and the conservative resolution is off. `PUT
  /api/backends` rejects `fast: true` on a model under a backend whose adapter declares no
  fast-mode delivery (R52), using the shared field-error envelope and without partially persisting
  the document — the same explicit-capability rule R39 applies to effort.
- **R51** — `GET /api/backends` reports each model's `fast`. Every surface
  that chooses a launch runtime shows a fast-mode control only for a model that declares `fast`,
  defaults it to off, and clears the selection when the backend or model changes — the same reset
  rule R7 applies to the model and R37 applies to effort. Settings can turn a model's `fast`
  declaration on and off.
- **R52** — Fast-mode capability is offered only for `claude-acp` and
  `codex-acp` **chat**. Both adapters accept fast mode only as a post-session configuration option,
  so there is exactly one delivery mechanism, unlike effort's three (TS-04.R18). Claude's
  interactive executable exposes no fast-mode launch flag, so Claude **terminal** has no fast-mode
  capability and a terminal launch never carries one; `opencode-acp` and `antigravity-acp` expose
  no mechanism at all.
- **R53** — A `codex-acp` backend with `autosync_models` (R28) also sets a
  synced model's `fast` from the local cache's `additional_speed_tiers` containing `"fast"`. This
  stays add-only under R28's rules: it never edits an existing model entry, including one that
  already declares `fast`, and a cache entry without speed tiers simply contributes none. Claude's
  configured-model sync in R45 does not discover fast-mode capability, so Claude declarations remain
  hand-written, exactly as R38/R45 split effort discovery.

### Adapter and capability matrix

- **R8** — All backend types use the common ACP chat runtime and normalized transcript,
  permission, persistence, SSE, stop and resume/switch surfaces. Provider differences are confined
  to the backend adapter and launch composition; they do not create a second chat runtime.
- **R9 — retired 2026-07-15:** The Zed-era `claude-code-acp` executable and its unverified chat
  `--settings` passthrough were replaced by the official Agent Client Protocol adapter in R29.
- **R10** — `codex-acp` launches `codex-acp`, attempts native same-backend resume/model switch, and
  uses ACP-derived chat status. Its real hook-settings registration remains unverified and no hook
  settings argv is injected.
- **R11** — `opencode-acp` launches `opencode acp`, uses provider-qualified model ids, strips
  inherited `CLAUDECODE`, `OPENCODE_CONFIG`, and `OPENCODE_CONFIG_CONTENT`, and has no lifecycle-hook
  registration. With effective skip-permissions true, Chuck injects an ephemeral
  `OPENCODE_CONFIG_CONTENT` permission block; with it false, ordinary ACP permission requests use
  the shared gate.
- **R12 — retired 2026-12-01:** The `openhands-acp` adapter was removed under R86.
- **R13** — Chat is supported for every backend. Terminal launch, resume and switch are supported
  only for `claude-acp`; all other types return `422 terminal_unavailable`. The New Agent UI hides
  or disables Terminal for those types rather than offering a combination the server rejects.
- **R14** — A same-backend resume supplies the prior native session id for every adapter; a
  cross-backend switch has no compatible native id and uses Chuck's bounded history-primer
  handoff on the same stable `agent_id`.
- **R15** — Every chat launch receives Chuck's scoped HTTP messaging MCP entry through the ACP
  `mcpServers` session parameter. Whether each real CLI/version accepts that registration is an
  external compatibility gate, not inferred from fake-ACP success.
- **R43** — Chuck launches every `codex-acp` process (launch, resume, and switch)
  with `CODEX_HOME` pointed at a Chuck-owned directory instead of the user's personal Codex
  home, so Codex writes its rollouts and native session index there and Chuck-created Codex
  conversations never appear in the user's native `codex` resume picker or Codex app history.
  Chuck's own transcript, archive, search, and every session created after this behavior ships
  resume from that same dedicated home. Isolation is always on for `codex-acp`; there is no per-agent
  or per-backend toggle. Sessions already written into the personal home are not moved and may no
  longer native-resume through Chuck after the change; the user may archive those natively.
  Claude, OpenCode, and Antigravity are unaffected.
- **R44** — Before every `codex-acp` process starts, Chuck refreshes its dedicated
  home from the user's effective Codex home (`${CODEX_HOME:-~/.codex}`): configuration,
  authentication, skills, agents, rules, plugins, and MCP setup are copied into the private profile,
  while Codex session/history data is never copied. The refresh is one-way: the personal home remains
  authoritative; additions, edits, and removals appear in the private profile at the next process
  start, and Chuck never writes through to the personal home. A rejected refresh leaves the prior
  private setup intact; a switch detects that rejection before stopping its working Codex runtime.
  Chuck's own
  configuration-federation discovery (FS-08) and Codex model autosync (R28) keep reading the user's
  real Codex home, so a bound source or an `autosync_models` backend behaves exactly as before.

- **R39** — Effort capability is offered only for `claude-acp` (chat and terminal) and
  `codex-acp` (chat). `opencode-acp` and `antigravity-acp` expose no effort mechanism, so a model
  under one of those backends that declares `efforts` is rejected by `PUT /api/backends` with a
  field-level error rather than accepted and silently ignored at launch — capabilities remain
  explicit per backend as R26 requires.
- **R40** — For `claude-acp` chat, the chosen effort is applied immediately after the
  native session is created rather than as part of creating it, because the adapter accepts effort
  only as a post-creation session setting and Chuck will not write a person's native Claude
  settings files to seed it (FS-08.R7). If that application fails, Chuck stops the just-started
  agent and fails the launch with a bounded error; it never leaves a running agent at an effort the
  person did not choose. Codex chat and Claude terminal carry effort as part of starting the
  process, so they have no such window.

### Credential feedback

- **R16** — `PUT /api/backends` persists a structurally valid normalized document even when a
  credential probe is `failed` or `skipped`, then returns one best-effort bounded result per
  backend: `{status:"ok"|"failed"|"skipped", detail?}`. Network/tool absence cannot destroy or
  reject otherwise valid configuration.
- **R17 — retired 2026-07-15:** The direct system `claude auth status` probe was replaced by the
  selected adapter's bundled-Claude probe; current provider readiness behavior is R34.
- **R18** — Credential probes use the merged backend/model environment, have a six-second deadline,
  sanitize returned output, and classify missing CLIs/keys, timeouts, network errors and unfamiliar
  responses as `skipped` rather than inventing success.
- **R19** — The onboarding backend step is complete only when the current default backend/default
  model probe returns `ok`; its result is cached for 60 seconds and invalidated by a backend save.

### Shared launch support

- **R60** — Backend catalog responses include read-only launch support for every
  registered backend type, including types with no configured backend. For each of chat and
  terminal, support reports whether that interface is implemented and whether it can deliver effort
  and fast settings. This describes Chuck's integration, not executable installation, account
  entitlement, a model's declared choices, or a live session's availability. The existing support
  matrix in R13/R39/R52 is unchanged. The metadata is not user-editable configuration and creates
  no stored preference, session data, or retention change.
- **R61** — New Agent uses R60's selected backend/interface support for its launch
  choices. Terminal still also requires the host's terminal availability; effort choices require
  both interface support and the model's declared levels, and fast requires both interface support
  and the model's declaration. Existing model/default/effort selection and fast-reset behavior is
  preserved. Missing or unusable support metadata offers no optional Terminal/effort/fast action,
  explains that launch options could not be loaded and offers retry; it does not infer support from
  a backend name or silently submit an already selected unsupported setting. An existing selection
  needing support verification blocks launch until support is refreshed or the person clears it.
  This does not add a support gate to an otherwise ordinary chat launch without optional settings.
  Server validation and live session checks remain authoritative.
- **R62** — Settings offers new effort declarations only when the backend supports
  effort on at least one implemented interface, and offers a new fast declaration only when chat
  supports fast. An unsupported declaration already in the draft, including after a backend-type
  change, stays visible with the reason and an explicit way to clear it. Clearing effort also clears
  its default; clearing fast turns it off. Changing type, refreshing support, or hiding a control
  never silently removes model declarations or unrelated edits. When support cannot be loaded,
  prevent new declarations and offer retry while preserving the draft and explicit clearing actions.
  Existing field-level server validation still rejects an invalid save; support metadata grants no
  bypass. This qualifies R37/R51's Settings controls without changing which catalogs are valid.
- **R63** — The dashboard's Switch runtime dialog also uses R60's backend terminal
  support combined with host availability, replacing its use of the browser Terminal allowlist.
  When support metadata is unavailable, offer retry and withhold an unverified Terminal switch
  without silently changing the selected target. Existing backend/model/effort choices, reset rules,
  running-agent eligibility and server-side switch/rollback behavior remain unchanged.
- **R64 — retired 2026-10-03:** Unshipped bundled-default/temporary-local recovery replaced by R68–R74.
- **R65 — retired 2026-10-03:** Unshipped opt-in local selection replaced by the local default in R68–R69.
- **R66 — retired 2026-10-03:** Unshipped bundle-recovery notices replaced by R72–R73.
- **R67 — retired 2026-10-03:** Unshipped automatic retry/reversion removed; R70–R73 require explicit recovery.

### User-installed Claude and Codex providers

- **R68** — Claude and Codex use the user's installed provider executable by
  default, not the provider copy shipped as an adapter dependency. Packaged Chuck continues
  to own its ACP adapters, SDK dependencies and Node runtime. Claude terminal uses the same selected
  provider as Claude chat; other providers and terminal eligibility are unchanged. Updating a
  provider can enable its newer models without updating Chuck, provided the existing adapter
  can deliver their settings. Chuck does not promise support for every future provider version
  or a new provider feature merely because the CLI was updated. This supersedes the provider-binary
  default, not the adapter/session contracts, in R29 and TS-04.R13.
- **R69 — retired 2026-10-03:** Unconditional override authority replaced by mode-scoped R76.
- **R70** — Selection is resolved for every new provider process: launch, resume,
  clone where it starts a process, switch and rollback, task/pipeline activation, wake, and Claude
  terminal. In Installed mode, a normal provider update at its installed launcher path is picked up by the next
  process without restarting Chuck. A newly installed CLI outside the dashboard's inherited
  search path may require an explicit path or a dashboard restart. Running agents are not restarted
  or deliberately rebound; frozen model/effort/prompt and native session identity remain unchanged.
  No per-conversation provider installation or provider-version pin is created. Codex's private
  session home and one-way personal-setup refresh remain R43–R44. Missing/invalid executable and
  recognized runtime-incompatibility errors during resume/wake preserve the conversation and fail rather than creating a fresh
  session to hide it; this is not a general rewrite of FS-01's other lifecycle fallback rules.
- **R71** — Model discovery provides candidates, not version certification.
  Codex keeps schema-validated, visible, add-only imports from the personal cache; `client_version`
  is provenance, not an exact-match eligibility gate. A different or missing cache version alone
  produces neither an import refusal nor an incompatibility warning. This supersedes R59/A29 when
  shipped and extends the existing best-effort local-override behavior to the default. Claude keeps
  R45's configured-selector import and R46's aliases; neither provider gains a network model scan.
  Exact provider model strings can still be added in Settings without a Chuck release.
  Existing entries, effort/fast declarations and defaults are not rewritten. A missing, unreadable
  or malformed source remains a non-blocking skipped import, and a discovered model may still be
  refused by the provider/account at launch.
- **R72** — Settings and New Agent identify the selected provider source and
  executable for a saved backend/model, with a last-checked version when known; these are next-start details, not a claim
  about a running process. Unknown version is not incompatibility and does not disable launch.
  **Refresh provider** rechecks the saved backend/selected model, obtains bounded runtime/readiness
  feedback, and runs that backend's existing add-only import only if model autosync is enabled.
  It neither enables autosync nor saves an unsaved Settings draft. Settings runs one refresh at a
  time; edits made while it runs survive, and only its added models join the draft. New Agent uses configured
  backend/model identities; new or changed unsaved Settings entries say **Save to check provider**
  instead of showing saved metadata as the draft's result. On success the available models
  refresh without discarding role/project/prompt/model selections or selecting a newly discovered
  model. On failure the form remains and identifies the failed check/import/save stage. Reads and
  opening a form do not execute a CLI just to display its version. Runtime diagnostics are response
  metadata, not new persisted user configuration or a new session/history store.
- **R73 — retired 2026-10-03:** Installed-only recovery replaced by source-aware R77.
- **R74** — Login guidance, credential readiness and launch use the same provider
  selection for the named backend/model. A missing executable reports installation needed, not bad
  credentials; an unaskable version/status probe remains unknown/skipped. R16–R19's best-effort save
  and onboarding rules otherwise remain. The desktop owns executable editing and refresh; the phone
  inherits the selected runtime for its existing launch flows but gains no paths, environment data,
  executable editor or new remote configuration authority.

- **R75** — Each Claude/Codex backend offers **Installed provider (default)** or
  **Chuck bundle** in its existing Settings definition. There is exactly one managed provider
  bundle per provider in the running Chuck release, shared by all backends selecting it; there
  is no per-model/per-chat bundle, version picker or historical bundle manager. Both choices use
  the same managed adapter/SDK stack. Missing mode means Installed, including existing backends.
  A saved choice applies to subsequent process starts under R70, never hot-switches running work,
  and persists until explicitly changed. New Agent reports the choice but does not add another
  selector. Saving uses the ordinary Settings interaction, not a second confirmation modal.
  Explain beside the choice that Installed follows the user's updates, Bundle follows Chuck
  releases, and neither promises new models/account access or safe downgrade of native sessions.
- **R76** — In Installed mode, executable overrides use model > backend > inherited
  environment precedence, then discovery. The advanced backend field uses existing
  `CLAUDE_CODE_EXECUTABLE`/`CODEX_PATH` keys; editing/clearing it preserves other env, model overrides,
  models and defaults. Invalid winning overrides fail rather than falling through. Bundle mode
  uses only its managed executable: stored/ambient executable overrides are inactive, not deleted,
  and Settings says so. Returning to Installed restores their effect. Mode changes preserve all
  unrelated configuration and never write a managed absolute path into user environment settings.
- **R77** — Recovery follows the selected source. Missing/old Installed providers
  offer official install/update instructions, path repair where applicable, or a link to the
  backend's Bundle choice. A missing Bundle offers Installed or repair of the Chuck installation;
  an old Bundle offers Installed or Chuck update guidance without promising an available release
  fixes it. Known adapter incompatibility may require a Chuck update. Unknown errors do not
  guess; failed input stays intact. Recovery links do not save the choice or retry work: the person
  saves Settings and explicitly retries. No automatic source switching/reversion, provider install/
  update, model substitution or prompt replay. Server availability checks remain authoritative.
  Auth/readiness use the same selected executable and existing profile rules. Missing bundle and
  recognized provider/session-format incompatibility on resume fail without replacement sessions;
  no downgrade conversion is introduced. This qualifies R74's installation guidance by source.
- **R78** `(planned)` — Compatibility support targets the current managed stack and a current
  installed provider, not every historical release. Existing optional controls consume effective
  server/session capabilities, not frontend provider-version tables. Where the adapter's advertised
  feature assumes a provider capability (including Steer), the integration must validate that
  assumption or withhold the feature with bounded update/source-choice guidance. Essential protocol
  incompatibility refuses launch; an unavailable optional feature does not disable unrelated chat.
  Do not silently weaken permissions, substitute model/effort, or reinterpret Steer as Send.
  Unknown version alone is not incompatibility. Testing and compatibility work are capped by
  TS-06.R31; this is not an obligation to build old-version emulations or a new capability framework.
- **R79** — Provider model policy is reported, not overridden. When the provider
  refuses a launch or mid-session model because of a managed allow list, a denied model or a
  model-switch policy hook, the refusal surfaces as the existing rejected launch or switch (FS-03.R23,
  FS-01.R26) with the provider's reason. The agent header and stored runtime show the model the
  runtime reports as active, never the requested one. Chuck does not pick a substitute model, retry
  with another model or hide catalog entries from provider policy it cannot read.

### Subscription quota views

- **R80 (implemented 2026-11-12)** — **Claude and Codex have distinct subscription-window views.** Each
  supported subscription view names its provider and shows separate **5-hour** and **Weekly**
  windows with remaining percentage (100 minus the provider's used percentage), the corresponding
  reset date/time in the viewer's local time without a timezone label, and last checked time.
  Values describe that provider session's subscription, never Chuck's context meter, token counts,
  spend estimate or an inferred installation-wide account. Do not combine unrelated backend
  credentials or sessions without provider account identity evidence. Missing percentages/times
  read unknown individually, except that a 5-hour window without a percentage is omitted and a
  5-hour reset time that is missing is left out, because some subscriptions have only a Weekly
  window (amended 2026-12-02); absent subscription support reads unavailable, never zero usage.
  Passing a reset or restoring an old observation does not claim refreshed allowance. Retained
  stale data remains visibly last observed, and a failed read preserves it with its failure reason.
- **R81 — retired 2026-11-11:** unshipped ACP-only delivery with snapshot/refresh left TBD; the
  operator approved a native provider read, so R83 replaces it and keeps its presentation rules.
- **R83 (implemented 2026-11-12; packaged live receipts owed)** — **Each backend has one quota snapshot
  that every one of its chats shows.** Chuck keeps one current snapshot per backend quota scope:
  the configured backend together with the provider routing its agents were launched with, so
  two agents share a snapshot only when they use the same backend and the same routing. This
  replaces R80's per-session scope; R80's ban on combining unrelated backends or credentials
  stands. Chuck fills the snapshot automatically, through the packaged adapter of any running
  session in that scope: when a session starts, after any of its sessions' turns ends, and once
  shortly after a displayed reset time passes. There is no Refresh control, no polling and no
  read started by opening the view. Every chat of that scope, running or stopped, shows the same
  two R80 windows and last-checked time, so an idle chat reflects usage by its siblings. A read
  spends no model turn and sends no conversation prompt, `/usage` or `/status` command; it scrapes
  no transcript or command text, uses no separate provider login, and changes no transcript,
  context usage, turn ownership or agent state. No session is started or woken to read; with no
  running session in the scope the snapshot simply ages under its last-checked time. A scope
  authenticated without a subscription reads **Unavailable** with that reason.
  A failed read keeps the previous values under R80's stale treatment with the failure reason.
  Only **5-hour** and **Weekly** are shown or exposed: a provider window that cannot be identified
  as one of them stays unknown, and model-specific weekly windows, extra-usage or credit balances,
  plan name and account identifier are neither displayed nor returned to API clients. An ordinary
  usage update may still populate one observed window without implying the other is known, and
  quota utilization authorizes FS-01.R40's interrupted-work continuation only as FS-01.R59
  specifies. A compact,
  keyboard-operable **Subscription quota** disclosure in the chat header shows the active
  provider's two quiet rows, separately from context usage. Known usage has a labelled percentage
  meter; unknown/unavailable values have explicit text rather than an empty zero-valued bar.
  Closing/opening the disclosure does not start a runtime, a read or a provider turn. Use the
  current header's type/spacing/semantic colors and no new motion, theme or preference.
- **R100 (implemented 2026-12-20) — The desktop chat header shows quota as a meter beside
  context usage.** This refines R83's desktop presentation; the phone keeps R83's disclosure
  and FS-20.R64's line. The disclosure's summary is a second meter beside **Context usage**,
  built the same way, so the header gains no row. It names the quota (the model group's label,
  otherwise the provider) and shows the share left of the known window with less left, the
  5-hour one on a tie. Under it, a line names that window and the time until it resets
  (`5-hour · resets 2h 14m`). The share and its fill use FS-20.R64's levels and colours, so a
  share with plenty left is in the secondary text colour over a faint track. A retained value
  that is no longer current is dimmed, and its heading row's accessible name says so. A value
  becomes not current at its reset, not at the next minute's countdown. With no known share,
  the summary reads **Unavailable** or **Unknown**, and the line gives the last-check time or
  says it has not been checked. When the header is too narrow for both meters beside the
  agent's name and the header's controls, including a stopped chat's Resume, only the quota's
  heading row (name and share) stays, under Context usage.
  Opening it shows a panel over the transcript with R83's
  content: each window's share left with a meter in the same colours, its reset as time until
  and clock time (`Resets in 2h 14m · 1:02 PM`), and the last-checked time. Unknown,
  unavailable and stale values keep R83's explicit text. The panel closes from its summary, on
  Escape, and on a pointer press anywhere outside it.

### One provider action in Settings

- **R84** `(implemented 2026-11-24)` — A Claude or Codex backend in Settings has one primary provider action.
  With unchanged provider settings, **Refresh provider** checks the current saved provider and
  imports newly configured models if autosync is enabled. An unrelated dirty backend cannot
  disable it. With edits to that backend, **Save & check** applies only that backend's valid
  changes and checks the provider they select, without a separate save click. Any catalog-wide
  edit that needs a coordinated change, such as transferring the default between backends, is
  handled through the existing catalog editor. Both actions show progress and report which
  settings were saved, what was checked and the actionable result. If a save fails, the draft and
  prior saved settings survive. If the check fails after saving, the result identifies the saved
  state and how to retry. No result claims to verify newer edits. Other backends' unsaved edits
  survive, and stale writes cannot overwrite newer saved settings. Source, executable, model,
  environment and native configuration management remain available in **Advanced**. A result
  that needs one of those controls offers a direct path to it. This replaces R72's save-first
  restriction in Settings. The New Agent refresh behavior and existing API operations remain
  available. Saved changes apply on subsequent starts under R75.

- **R85** `(implemented 2026-11-24)` — On desktop, first-run provider setup and New Agent show an **Open backend
  settings** link on an identified provider setup error. It opens Settings → Backends in a new
  tab and brings the affected backend and relevant controls into view. The original form stays
  open with its input. If the backend was removed, show the Backends list and explain that the
  requested backend is unavailable. On return, update the affected provider's readiness or
  next-start information without starting a chat or retrying a launch. Phone setup errors retain
  their existing desktop repair guidance under R74.

- **R86** `(implemented 2026-12-01)` — Remove OpenHands from Chuck's supported backends. Setup, Settings,
  launch choices and the API offer the remaining providers with their existing defaults and
  opt-in rules, including opt-in Antigravity (R87). Requests to create or save the removed type
  use ordinary unknown-type validation. The sole operator has never used this provider. The
  removal needs no compatibility mode or historical-session recovery. Releases through v0.27.0
  seeded an unused OpenHands row into every catalog, so reading a stored catalog ignores rows
  of the removed type and keeps the supported backends, models and default; the next catalog
  write omits them. Other unknown stored types still make the catalog unreadable.
  On delivery this supersedes the OpenHands portions of prior requirements and acceptance gates.

- **R87** `(implemented 2026-11-29; signed-in packaged acceptance owed)` — An operator can add **Google Antigravity CLI** as a chat backend in
  Settings and select it wherever Chuck accepts a configured chat backend, including the API,
  tasks and pipeline stages. Setup uses the operator's installed `agy` and personal Google
  sign-in. Chuck stores the backend and model selection in its catalog. Antigravity owns the
  credentials and native conversation. Fresh and upgraded homes gain the backend only on explicit
  creation. Existing backend selections and defaults survive setup. This extends R2/R6's type
  union when shipped; R5's seed membership remains independent of the types available to add.
  A missing executable, required sign-in or unavailable selected model identifies the failing
  step and preserves the operator's draft or saved conversation for retry.
- **R88** `(implemented 2026-11-29; signed-in packaged acceptance owed)` — Antigravity chat honors the selected Gemini model, project and additional
  directories, Chuck instructions alongside native instructions, scoped coordination tools and
  Chuck's ordinary tool approval and cancellation controls. Stop preserves Chuck's transcript.
  Resume uses the same agent and conversation, presents each historical event once, and restores
  the selected model before the next turn, including an automated one. Failure to apply the
  selection stops that turn and identifies the affected model. The initial scope is supervised
  chat with personal sign-in and Gemini models. Terminal mode, bundled installation, provider
  federation and subscription-quota reporting fall outside this scope.

### Managed ACP refresh

- **R89** `(implemented 2026-12-09; credentialed acceptance owed under A57–A59)` — Refresh Chuck's packaged Claude and Codex adapters without changing
  the operator's configured backends, models, defaults or Installed/Bundle selection. New
  processes use the refreshed managed stack; already running work is not restarted by the
  refresh. Existing desktop, phone and operator-CLI chat behavior remains available: streaming,
  attachments, ordinary permissions and agent questions, coordination actions, queued Send,
  explicit Steer, subscription quota, background work, native subagents and message Edit/Fork.
  Existing gates still require their own evidence; an adapter release does not establish
  provider acceptance. Other backends and Claude terminal keep their existing contracts.
- **R90** `(implemented 2026-12-09; credentialed acceptance owed under A58)` — Simpler upstream delivery may replace Chuck-specific delivery only
  while preserving the selected persona, awareness, native instructions, workspace, model,
  effort and Fast settings on every affected start or continuation. Explicit unsupported or
  refused required model/effort selections fail through the existing bounded recovery path
  before submitted work executes. Unavailable or refused Fast keeps R55/R57's normal-speed
  fallback and records Fast off; it does not become a launch failure. Missing effective-setting
  evidence keeps its existing Unconfirmed treatment.
  A saved request is not displayed as the effective selection. Instruction changes must be
  effective at the point Chuck promises, rather than silently waiting for a later compaction.
  This qualifies the delivery timing in R40 and the Codex startup description in §3 when
  shipped, without weakening their fail-before-prompt behavior or R78–R79.
- **R91** `(implemented 2026-12-09; credentialed acceptance owed under A57/A59)` — The refreshed stack preserves Chuck's existing ownership of accepted
  input, tasks, pipeline stages, quota continuation and conversation history. Idle Steer must
  not consume input before the host can admit its ordinary turn. Stop, cancel, provider exit
  and restart retain the existing settlement and recovery behavior; late background output
  cannot complete a different turn. Resume preserves native identity and shows historical
  events once. Edit/Fork retains every required complete native turn, including trailing tool
  results, and Edit retains its existing guarded replacement behavior. The refresh introduces
  no catalog or Chuck-history migration and no native-history rewrite for compatibility.
  Incompatible Installed/Bundle providers use R77's explicit repair and retry paths, preserving
  saved work and the chosen source instead of substituting a provider or fresh session.

### Expanded Antigravity support

Each planned extension below supersedes the corresponding Antigravity exclusions in R87–R88 and the
existing interface contracts only when that extension ships. Support depends on the selected
executable, interface and operation. A missing provider primitive leaves the corresponding work open
with its required evidence recorded. Installed chat remains available.

- **R92** (partially implemented, packaged provider acceptance owed) — First chat and Settings offer explicit Antigravity creation, terminal-attached
Google sign-in, readiness recheck and add-only discovery of selectable model IDs. Installed remains
the default source. Existing catalog entries, selections, aliases and drafts survive failed checks
and upgrades. A signed-in provider can still refuse a particular model. Effort, Fast and permission
mode use the choices the selected model and interface can honor.

- **R93** (planned) — Desktop and phone chat details, the phone agent bar and active-backend project
rings use one passive quota observation for the confirmed native model's provider group on the
same effective account and route. Details label the group, count-only allowances and last
observation. The phone groups running agents by backend, proven account/route scope and model
group, with meters only for known shares. Stopped chat details use a still-attributable cached
observation or show unavailable. Opening a view starts no read or conversation. A failed read
may leave a labelled stale observation while attribution holds. An unsupported or unprovable
selection shows unavailable, including after account rebind or model change.

Display qualifies independently of recovery. Eligible interrupted chat, task, stage and room
work uses the existing continuation policy and cancellation controls only on qualified terminal
exhaustion with an authoritative applicable reset or independently qualified same-selection check.
The operator sees the existing quota wait or attention state and retains ordinary manual controls.
Missing evidence, changed or unprovable selection and explicit provider intervention keep the
work manual. The existing owner, approvals and no-replay behavior apply across restart.

- **R94** (planned) — For Antigravity, the action shown and the submitted request must each
meet the operation's qualification and the existing lifecycle and ownership checks
(FS-01.R36/R61/R63/R64, TS-04.R132). Clone and Fork from here at the head share one route.
They create an independently resumable conversation at the stable, successfully completed
native head. A cancelled or failed head cannot use this route. Earlier Fork from here requires
its own supported point and proof that the new conversation includes the entire selected turn,
including trailing tool results, and excludes subsequent turns. First-message Edit requires
native fork support and separately qualified replacement from the original starting context,
with the original attachments. Later Edit requires native fork support and separately qualified
conversation-only rewind and read-back of the same native conversation. Saving follows the
existing Edit flow and regenerates once. History operations leave the operator's files alone
and retain existing permission boundaries.

Unavailable operations explain whether support is absent or unconfirmed, the selected boundary
lacks proof, or work must settle. A stopped chat with stale support asks the operator to Resume
to recheck. Withdrawal refreshes the actions and a stale submission is refused. Other qualified
actions remain available where their own conditions hold. Failed fork setup leaves no visible
child. While Edit awaits an unknown rewind outcome, retain the replacement text and block input
and conflicting history actions. Resume retries read-back. A proved unchanged history offers
Edit again and Discard. A proved cut completes the same edit; uncertain replacement delivery
requires explicit recovery. Archive and Delete remain available under FS-01.R63.

- **R95** (planned) — Follow-up formulation prefers an independently qualified isolated native
branch with the complete frozen source context. An independently qualified fresh route uses frozen
excerpts on the same effective provider selection and model. Busy parents keep working and stopped
parents stay stopped. When a route loses qualification or the origin selection or revision changes,
refuse that route or fail the attempt as stale as specified by TS-04.R133. While allocation or
disposal is unresolved, report cleanup owed and block fallback and generation retry for that item.
Capture and manual editing remain available. After cleanup settles, explicit retry reselects
context. Only the current item and attempt may receive a generated result.

- **R96** (planned) — Expose supported Steer, questions, attachments, command and skill picks,
context usage, thinking, notices, tool diffs, structured file reports, native child activity and
targeted background Stop on their existing surfaces. Queued input and ordinary approvals remain
usable on older builds. Tasks, stages and Think Tanks can use skills, mail, wake, approvals and
scoped results through the configured chat backend. Each outbound control is available only
while its operation is independently qualified and advertised for the current session. Inbound
activity can remain visible without a corresponding control. Desktop, phone and API background
Stop apply only to the selected running, stoppable activity from the issuing generation. Stale or
ineligible requests are refused. Acceptance shows a pending Stop until a correlated terminal event
settles it. Refusal or a missing terminal event keeps the last reported activity state and uses
the shared error and recovery feedback. Coordinated results use the existing scoped callers and
ordinary approval flow. On the qualified Antigravity coordination route, an ordinary task report
can settle only the task execution and turn that issued it. Approval authorizes the original
invocation. If its execution is missing, no longer current or reassigned, the report is refused
with a reason and leaves results, release and dependents untouched. A new report must come from
the execution that owns the work. Existing report callers outside this route retain their prior
contract. Cancellation or restart preserves one committed outcome or exposes an
explicit interruption through the existing task, run or room recovery flow. Releasing a borrowed
agent preserves unrelated private work.

- **R97** (planned) — Offer Antigravity terminal Launch, Resume and Switch only for the selected
  backend item, effective provider selection, actual driver and qualified operation. Omitted
  drivers use the normal xterm default for Launch and a new terminal Switch target. Terminal
  Resume uses the saved driver unless explicitly selected, and a Switch retaining the terminal
  interface keeps its current driver unless explicitly changed. Archived entries without a saved
  driver use the documented xterm default. Desktop controls and API preflight share the same
  eligibility and reason. Missing or stale proof returns `terminal_unavailable` before changing
  ownership. This is the planned Antigravity exception to FS-01.R15 and FS-07.R2. Cross-backend or
  primer handoffs involving Antigravity terminal remain excluded.

  A qualified generation honors the approved working directory, additional directories, model and
  additive persona with launch-scoped hooks. User and project profiles, sign-in and ordinary
  approvals retain their existing behavior. The operator answers approval prompts in the terminal.
  Terminal agents remain excluded from mailbox recipients under FS-07.R19. Terminal admission
  grants no chat-only coordination or unattended approval authority.

  Launch reports success after confirming the root native conversation and effective inputs. Stop
  preserves that identity and the archive. Resume and each supported Switch direction confirm the
  requested conversation before claiming native history. Status and per-turn limits follow real
  prompt, approval and completion boundaries. A target rejected during Switch preflight leaves the
  source live. During cutover the UI/API expose pending startup or recovery. A late target failure
  reports rollback only after restoring the source interface, driver, frozen inputs and native
  conversation. Failed restoration leaves recoverable history and a reason. Unverified cleanup
  keeps the current generation actionable through Stop/reconciliation and prevents a replacement
  from starting. Viewer disconnect alone leaves the generation running.

- **R98** — A person can explicitly preview, bind, refresh, override and unlink native
  Antigravity setup through the existing configuration-source controls under FS-08.R38–R42.
  Show source provenance, scope and stale/unsupported fields. Personal sign-in remains
  provider-owned, existing permission policy applies, and plain opt-in chat remains available
  with no binding. Connected starts and model delivery require the applicable A66 receipt.

- **R99** (planned) — On release targets with an approved, qualified runtime the operator can
  explicitly save Bundled Antigravity in the existing backend Settings. Installed is the default
  and remains independently selectable. The choice applies to subsequent process starts. Settings
  identifies the saved source and available version, explains that Bundled updates with Chuck,
  and offers source-specific repair. A saved Bundled choice whose runtime is missing, invalid or
  unqualified stays visible. Operations that need that runtime refuse before starting it, even
  when Installed is available. The operator can repair Chuck or explicitly save Installed and
  retry. Source changes and application rollback leave provider-owned executables, sign-in and
  native session data with the provider. Session compatibility still depends on the selected runtime.

- **R101** (planned) — Before starting a rollback to a Chuck release that predates Bundled
  Antigravity, disclose that the older release will use Installed while the saved choice remains
  dormant. Where the older release can open the state database, its Settings and API retain the
  full catalog. FS-10.R28 defines the v0.29.0 database compatibility limit. Upgrading again
  restores the saved Bundled choice on the surviving backend and retains edits saved while downgraded, including
  models, defaults and overrides. Deleting and recreating a backend with the same ID through
  Settings does not carry the opt-in to the new definition. A failed save leaves the previous
  choice and catalog available for retry. If a save's result is uncertain, reload the persisted
  catalog before retrying.

### Installed CLIs only

- **R102 (planned)** — For Claude Code, Codex and Antigravity, use only the operator's
  executable. Remove the source selector, bundle availability, update copy and bundle actions
  from Settings → Backends, first chat, onboarding, New Agent and error recovery. Keep the
  resolved next-start path, its origin, last checked version or unknown, existing path controls
  where supported and Refresh provider. Keep existing override precedence and profile isolation.
  Apply the same selection to checks, sign-in, quota, chat, supported terminals, sidecars and
  automated starts. This replaces R75–R77 and R99/R101 source choices and qualifies FS-04.R63.
- **R103 (planned)** — Existing installed and omitted selections continue unchanged. Remove
  source choice and bundle availability from the API. Reject requests for a bundle. Former
  bundle configurations are unsupported. No migration, repair screen or compatibility mode.
  Leave backends.json untouched on startup. Preserve running agents, credentials, history,
  native IDs and valid catalog customizations.
- **R104 (planned)** — In setup, Settings, launch and action errors distinguish missing CLI
  (official install link), unusable override (fix or clear), sign-in needed, unknown status,
  evidenced CLI incompatibility (update that CLI) and adapter failure (check Chuck). Include
  the affected provider, operation and required version only when established. Allow recheck
  and explicit retry without losing form input, draft or session. Preserve setup with another
  provider. CLI auth gives the corresponding repair and nonzero failure. Phone guidance directs
  repairs to desktop without disclosing paths. Automated callers get actionable failures.
  Never install, update, re-send work or start a replacement session as compatibility recovery.
- **R105 (planned)** — Apply R78 to installed providers alone. A version string, model cache
  or adapter advertisement alone cannot certify support. Unknown version alone permits ordinary
  chat. Block the affected start or continuation if required protocol, permissions or requested
  settings cannot be honored. Withhold an unsupported or unverified provider-dependent optional
  action with a reason where the operator would use it. If incompatibility first appears on use,
  report it and stop offering that action for the affected session while unsupported. Preserve
  unrelated chat. Never turn Steer into Send, drop a setting or claim a refused action succeeded.
  Reassess on a new process after CLI changes. Refresh must not relabel a running session.

### Antigravity model import

- **R106 (implemented)** — In desktop first-chat setup (FS-04.R62–R63), explain before
  adding or selecting Antigravity that confirming sign-in adds available models to that
  saved backend. On the first confirmed check for that backend in this setup visit,
  try once automatically. This includes an existing sign-in and **Check again** after
  terminal sign-in. Changing models, repeated checks and returning to the same backend
  after an attempt do not repeat it. A new setup visit can try again. Keep **Import
  models** for explicit retries and Settings refresh. These Antigravity imports are
  independent of R72's autosync setting. Settings checks, ordinary catalog
  reads, native configuration connection, startup and background activity never trigger
  import. Unknown sign-in retains explicit import and Try first chat. Confirmed sign-out
  offers sign-in guidance and skips import.

- **R107 (implemented, signed-in acceptance owed)** — Extend R92 to installed versions offering a verified pre-chat
  model list, including the tab-separated listing reported for agy 1.6.5. Use the
  saved backend and model's provider environment. Discovery may contact that provider
  to list choices. It must not open a chat, run workspace hooks, send a prompt or
  initiate login. Only save new, distinct provider IDs as model choices in that backend's
  ordinary local catalog. Keep aliases, existing entries, defaults, native settings,
  drafts and active sessions intact. Added entries survive setup dismissal and restart
  and remain editable and removable like manual entries. A later import can add a
  removed ID again. Retain no raw listing or discovery history. Agents and API clients
  see additions through ordinary catalog reads. Check-only requests stay read-only.

- **R108 (implemented)** — Show sign-in and import separately. Announce loading, the count
  added, no new models, or the failed step. If sign-in succeeded but the provider
  supplied no usable list, say so without guessing the cause. Refresh the picker in place
  without moving focus or changing selection. Access is confirmed at launch. Reject
  ambiguous, incomplete or stale lists as a whole. Preserve confirmed readiness and
  allow launch with existing choices after discovery failure. Offer retry and manual
  ID entry in backend settings. For a concurrent edit, require a reload before retry.
  Keep feedback with its original target. Leaving setup stops further automatic actions.
  An already submitted import may finish. After an uncertain response, reload saved
  choices before retrying.

- **R109 (implemented)** — On Antigravity chat launch and resume, accept a selected
  provider ID confirmed either literally or as its exact model family and thinking
  level together. Preserve the saved choice. A different family or missing or wrong
  level in a split reply fails before the first turn. This adds no effort control.

## 3. States & transitions

- **R20** — Saving Settings transitions the submitted catalog through validation → deterministic
  default normalization → atomic persistence → independent credential results. Validation failure
  leaves the previous document intact.
- **R21** — Launch selects a backend id and model id, resolves the provider model string and merged
  environment, strips adapter-forbidden inherited variables, adds adapter-owned values, and starts
  the adapter argv. Stop and crash cleanup remain common runtime behavior.
- **R41** — Launch resolves effort in one precedence order: an explicitly requested
  effort; else a bound configuration source's stored effort override (FS-08.R10); else the selected
  model's `default_effort`; else nothing is sent and the CLI selects its own level. This mirrors the
  model-inheritance rule in FS-08.R17 rather than inventing a level. The resolved effort is frozen
  into the session snapshot beside the model, so resume and switch restore it and the archive
  records what actually ran.
- **R54** — Launch resolves fast mode in one precedence order: an
  explicitly requested fast mode; else off. There is no configuration-source override and no model
  default, so a launch that asks for nothing runs at normal speed and Chuck never turns on a
  cost-increasing setting the person did not ask for. Unlike effort, what is frozen into the session
  snapshot is the fast mode that **actually applied** (R55), not the one requested — so the chat
  header, the dashboard card, and the archive stay truthful for a task- or pipeline-launched agent
  whose request could not be honored and whose launch nobody watched.
- **R55** — Fast mode is applied only when the live session advertises it.
  Both adapters return the session's available configuration options from session creation and
  resume, and both surface fast mode only when the session's current model really supports it.
  Chuck sends the fast-mode setting only when that advertisement includes it. A requested fast
  mode the session does not advertise **does not fail the launch**: the agent starts and runs at
  normal speed, its applied fast mode is off, and the chat header explains that this model does not
  offer fast mode (FS-03.R46). This deliberately diverges from effort's fail-closed rule in R40,
  because an unavailable speed boost leaves the agent cheaper and slower rather than wrong, and
  killing a working launch over it is disproportionate. Gating on the advertisement also removes an
  adapter disagreement rather than encoding it: the pinned Claude adapter rejects an unknown
  fast-mode option outright while the pinned Codex adapter accepts the call and silently ignores it.
- **R56** — Fast mode is not part of the runtime-switch tuple. Switch
  runtime continues to accept only interface, backend, model, and effort; it neither reads nor
  changes fast mode, and a switch preserves the agent's current fast mode across the resumed
  session. Fast mode changes on a running agent through the chat-header toggle instead
  (FS-03.R45), which the providers apply as an ordinary session setting with no process restart and
  no conversation rebuild — where switch runtime stops and restarts the CLI, which would be a
  disproportionate cost for a speed flag.
- **R57** — A chat agent's model, effort, and fast mode are applied as one
  ordered session-configuration step after the session exists: **model, then effort, then fast
  mode**. The order is load-bearing rather than stylistic, confirmed against a live pinned adapter:
  setting the model resets effort to that model's own supported or default level, and it can remove
  fast-mode capability outright, so applying either before the model silently discards it. Each
  setting is sent only when the live session advertises the adapter's declared option identifier for
  it (R55's gate, now covering all three), and each uses the value vocabulary the advertised option
  offers. Effort keeps its fail-closed posture from R40 and R42 and fast mode keeps its fail-open
  posture from R55; the shared step does not flatten them into one behavior, because an effort the
  person chose and did not get is wrong while an unavailable speed boost is merely cheaper.
- **R58** — For `codex-acp`, the selected model and effort are delivered as
  post-session configuration rather than as a session-creation parameter. **This corrects a defect:**
  the ACP session-creation request carries no model field in the pinned protocol, and the pinned
  `codex-acp` adapter reads none — a live check against the pinned adapter confirmed that a session
  created while requesting one model at one level came up on the user's own Codex default model and
  level instead, and that the same values applied cleanly as configuration options afterwards. Every
  Codex chat agent has therefore been running the user's configured Codex default rather than the
  model and effort chosen in Chuck, while `PUT /api/backends` validation, the New Agent picker,
  and the recorded session identity all reported the chosen values. Fixing this changes which model
  existing Codex agents run, from their next launch or resume onward; that is the behavior R7 and
  R21 already specify and the New Agent screen already promises. `claude-acp` is unaffected and keeps
  delivering its model through the session-creation metadata channel its adapter documents and reads.
  `opencode-acp` keeps today's delivery unchanged, because whether its pinned
  adapter reads that parameter has not been checked and an unverified change is not a fix.
- **R22** — Switch within one backend/model family attempts native resume. Switching to a different
  backend uses primer handoff. A failed target resume rolls back through the lifecycle rules in
  FS-01 rather than changing the backend catalog.

## 4. Edge cases & errors

- **R23** — Malformed version, multiple defaults, a backend with no models, an unknown default
  model, unknown type, or empty provider model string returns the shared field-error envelope; the
  server does not partially persist the invalid document.
- **R82** — Saving the catalog with a blank or whitespace-only backend display name is refused
  exactly as creating a backend without one is: `PUT /api/backends` returns the shared field-error
  envelope naming `backends.<id>.name` ("display name is required") and persists nothing, and the
  Backends editor shows that refusal without discarding the draft. A catalog already holding a
  blank name still loads; only the next save requires a name.
- **R24** — A missing executable fails launch rather than creating a running agent; a credential
  result of `skipped` is not proof that launch will work. Backend-specific recovery copy is a known
  deviation in §6.
- **R48** — A Claude chat adapter that exits or stops answering during `initialize`,
  `session/load`, or `session/new` fails launch/resume within 30 seconds for that stage. The error
  names Claude and the failed stage, gives bounded recovery guidance for a recognized resource,
  nested-launch, authentication, or runtime-compatibility failure, and never returns raw adapter
  stderr. No failed startup is left registered as a running agent.
- **R25** — Ambient adapter-specific environment that could override Chuck composition is
  removed according to R10–R11 and R29 before backend/model/hook values are applied. Other host environment
  variables remain inherited subject to the standing env-inheritance decision in FS-00/TS-05.
- **R26** — OpenCode and Antigravity expose no terminal mode or native hook surface merely because
  their chat adapter exists. Capabilities remain explicit per backend and interface.
- **R27** `(planned)` — `OPENCODE_PATH` selects the executable consistently for
  both credential probing and launch, and a missing/rejected CLI fails with backend-specific
  installation or incompatible-flag guidance instead of a raw transport-closed error.
- **R42** — A requested effort the selected model does not declare fails launch, switch
  runtime, and pipeline run start with a field-level error naming the effort field and the levels
  that model does declare, before any process starts — exactly as an unknown model does under R7.
  Chuck never substitutes a different level and never silently drops the request. A model whose
  declared levels are later edited does not retroactively change a frozen running or archived
  session (R4).
- **R49** — Creating durable work that will launch an agent later is a
  fourth rejection point under R42. A task's launch specification may name an effort (FS-16.R27),
  and because the task may sit armed for hours the request is checked twice: once when the task is
  created, so the person or agent that asked for the level learns immediately that the model does
  not declare it, and again when the task is admitted and its agent is launched, because the catalog
  is editable in between. Both rejections use the same field-level error and the same levels list as
  R42. Acceptance at creation is not a promise the launch will succeed.
- **R29** — `claude-acp` launches `claude-agent-acp` from the pinned official
  `@agentclientprotocol/claude-agent-acp` package, strips inherited `CLAUDECODE`, supplies the
  composed system prompt, model, additional directories and MCP registrations through the
  adapter's ACP session metadata, and after `session/new` or `session/load` explicitly applies and
  verifies the selected model through the adapter's advertised configuration option. This preserves
  native same-backend resume/model switch even when the loaded transcript carries the prior model.
  Chat status remains ACP-derived; Claude terminal launches continue to invoke the interactive
  Claude executable directly with their generated `--settings` hook file.
- **R30 — retired 2026-07-22:** Credential readiness limited Codex to `OPENAI_API_KEY`. Replaced
  by the native-sign-in-or-API-key behavior in R34.
- **R31** — A hand-edited `backends.json` that is syntactically valid but structurally incomplete
  (including a missing `backends` map or a backend with no models) is treated as unreadable on every
  read path. `GET /api/backends` returns the in-memory default catalog just as it does for a missing
  or malformed file; the logged diagnostic names `backends.json`. The file is not overwritten until
  the person explicitly saves a valid catalog.
- **R32** — `codex-acp` receives Chuck's frozen composed role/project prompt through its
  documented `CODEX_CONFIG` session-config overlay as `developer_instructions`, on both new and
  resumed chats. Chuck preserves unrelated keys from a valid existing `CODEX_CONFIG` object.
  Because the overlay value replaces Codex's native one, Chuck places the developer instructions
  Codex would otherwise use before the composed prompt: a pre-existing string overlay value, else
  the native value from the child's configuration (user `config.toml`, its active profile, then the
  launch project's `.codex/config.toml`), read after the profile refresh for that start. Malformed,
  non-object config, malformed native TOML, or a non-string `developer_instructions` fails that
  launch with a bounded configuration error; Chuck never silently drops the selected role or the
  user's configured guidance.
- **R33** — Fresh homes seed Claude's default model as `sonnet` (labelled as the current
  Claude Sonnet) and Codex's as `gpt-5.6-sol` (labelled `GPT-5.6-Sol`). Seed updates never rewrite an
  existing `backends.json`, change an existing default, or replace a person’s model entry.
- **R34** — Claude and Codex readiness recognize provider-native sign-in as well as the
  applicable configured API-key path. Chuck does not start or proxy native login; it only probes
  the resulting readiness and returns a bounded ready/unready/unavailable/failed outcome. For Codex,
  a valid native login and a valid `OPENAI_API_KEY` are independent acceptable readiness paths.

## 5. Acceptance criteria

- **A1** (R1–R7, R20, R23) — Valid types validate, deterministic defaults normalize, invalid
  catalogs fail without persistence, seeds include all three definitions, and Settings/onboarding
  preserve and expose the entire union. *Verified by* the `TestValidateBackendsConfig_*` suite, seed/config
  tests, `BackendsEditor.test.tsx`, and `BackendStep.test.tsx`.
- **A2** (R8–R11, R21) — Fake ACP launch→prompt→stream→stop/resume works for OpenCode;
  argv/env mapping is adapter-specific and skip-permissions behavior is pinned. *Verified by*
  `TestOpenCodeChatE2E`, `TestNewBackendAdapters`, and `TestSkipPermissionsEnvOpenCode`.
- **A3** (R13, R26) — Codex and OpenCode terminal launch/resume/switch requests are
  rejected `422`, while the UI never presents their Terminal choice. *Verified by*
  `TestCodexTerminalRejected`, `TestNewBackendTerminalRejected`, and New Agent modal tests.
- **A4** (R14, R22) — Same-backend native ids and cross-backend primer behavior preserve stable
  identity/history and reject/roll back bad transitions. *Verified by* `TestResolveResumeID`,
  `TestSwitchClaudeToOpenCodePrimer`, `TestSwitchRuntimeBackendSwapUsesPrimer`, and
  `TestSwitchRuntimeRollbackOnResumeFailure`.
- **A5** (R16, R18–R19, R34) — Saves persist independently of best-effort probe status; backend-specific
  probes, merged env and sanitized timeout/missing-auth outcomes are covered. *Verified by*
  `TestMergeEnv`, `TestOpenCodeProber`,
  `TestClaudeProberRetriesWithoutNoColor`, and config-handler/onboarding credential tests.
- **A6** `(GATED — real CLI credentials; Phase 7.4)` — With an authenticated `opencode` CLI, verify ACP handshake and one streamed turn, permission round-trip and
  skip-permissions behavior, stop, native resume or documented primer fallback, provider/model/env
  mapping, and HTTP `mcpServers` registration. Model and system-prompt delivery is checked at the
  effective provider, not at the request Chuck emits: OpenCode sends a top-level
  `systemPrompt` and depends on a top-level `model`, and neither member is in the ACP
  session-request schema (TS-04.R54). Until recorded, this backend passes fake-ACP tests but
  real-CLI compatibility is not claimed, and no out-of-schema member is removed before its real
  mechanism is known.
- **A7** `(GATED — real CLI credentials)` — Re-run live Codex chat launch/turn/stop/resume and the
  official Claude adapter plus Claude/Codex/OpenCode HTTP messaging-MCP registration
  against pinned versions before a release claims those external compatibility paths.
- **A8** (R28) — A `codex-acp` backend with `autosync_models` gains newly available user-visible
  Codex models on startup without duplicating or overwriting existing entries, changing the default,
  or including hidden models; a disabled flag, a non-codex backend, and a missing cache leave the
  catalog unchanged. *Verified by* `TestSyncCodexModelsAddsVisibleModels`,
  `TestSyncCodexModelsPreservesExistingAndDefault`, `TestSyncCodexModelsRespectsFlagAndType`, and
  `TestReadCodexModelCatalog`.
- **A9** (R29, R34) — The Claude adapter resolves to `claude-agent-acp`; its ACP v1
  initialize and session metadata shapes remain covered by the shared fake-adapter tests; and the
  credential probe delegates through `--cli`, including the no-color compatibility retry. The
  pinned package's real initialize/session/turn behavior remains part of the credentialed A7 gate.
  *Verified by* adapter, runtime parameter, and Claude credential-probe tests plus the gated real
  adapter acceptance suite.
- **A10** (R31) — Missing backend collections and null model maps fall back to a usable default
  catalog at the API boundary, while the editor also safely handles null collections:
  `TestReadBackendsRejectsIncompleteDocument`, `TestGetBackendsFallsBackForIncompleteDocument`, and
  `BackendsEditor.test.tsx`.
- **A11** (R32) — Codex new/resume process environments carry the frozen composed prompt in a
  merged `CODEX_CONFIG` `developer_instructions` value, without an unsupported ACP `systemPrompt`
  parameter; malformed overlays fail before spawning. *Verified by* runtime parameter and
  process-environment regression tests. A real authenticated Codex turn/resume remains part of A7.
- **A12** — A fresh backend catalog has the Claude `sonnet` and Codex `gpt-5.6-sol`
  defaults, while a pre-existing catalog remains byte-for-byte unchanged by seeding. *Verified by*
  seed/config tests.
- **A13** — Fake provider-native Claude/Codex readiness produces bounded outcomes
  without Chuck starting a login process or receiving credential bytes; Codex API-key readiness
  remains supported. *Verified by* credential-check tests and FS-04.A14's UI test.

- **A22** (R49) — A task created with an effort its model does not declare is
  rejected at creation with the same field-level error and levels list that a launch returns, and a
  task created with a valid effort whose model later drops that level fails its start attempt rather
  than launching at a substituted one: HTTP and task-dispatch tests.
- **A14** (R35–R38) — A catalog declaring per-model effort levels validates and round
  trips; a blank/duplicate level, an out-of-range `default_effort`, a `default_effort` without
  `efforts`, and a bracketed provider model string each fail with a named field and nothing is
  persisted; `GET /api/backends` reports the levels; New Agent offers exactly the selected model's
  levels, preselects its default, hides the control for a model declaring none, and resets on model
  change; and `autosync_models` fills levels for a newly synced model while leaving an existing
  entry's hand-declared levels and the catalog default untouched. *Verify by* backend validation and
  config-handler tests, Codex model-cache sync tests, `BackendsEditor.test.tsx`, and
  `NewAgentModal.test.tsx`.
- **A15** (R39–R42) — A Codex chat launch at a declared level reaches the adapter
  carrying that level; a Claude chat launch applies it after session creation, and an injected
  failure of that application leaves no running agent and returns a bounded error; a Claude terminal
  launch carries the level in its argv; an `opencode-acp` model declaring `efforts`
  is rejected at save; an undeclared level is rejected at launch, switch runtime, and pipeline run
  start with no process started; and precedence resolves explicit over source override over
  `default_effort` over omitted. Emission is checked against the pinned session-request schema, not
  against the shape Chuck asserted (TS-04.R54); live honoring stays A16's gated claim.
  *Verify by* runtime parameter/process-environment tests, the pinned-schema session-parameter
  check, a fake-ACP post-session failure regression, launch/switch/pipeline validation tests, and
  the federation precedence tests named in FS-08.A8.
- **A16** `(planned)` `(GATED — real CLI credentials)` — Against pinned authenticated Codex and
  Claude CLIs, confirm that a chosen level is actually honored by the running agent for Codex chat,
  Claude chat, and Claude terminal, and that an undeclared level surfaces as Chuck's rejection
  rather than a provider-side failure. Until recorded, effort mapping is fixture-tested against the
  pinned adapters but live provider honoring is not claimed.
- **A17** (R43, R44) — A `codex-acp` launch, resume, and switch set the child
  `CODEX_HOME` to the Chuck-owned directory, overriding ambient/backend/model values, so the
  rollout and native session index are written there and nothing is added to the user's personal
  Codex `session_index.jsonl`. Before each child starts, its private profile refreshes copied
  authentication, configuration, skills, agents, rules, plugins, and MCP setup from the personal
  home; source additions, edits, and removals arrive on the next process start, no source path is
  symlinked or written, and session/history data is excluded. A new isolated session resumes by
  loading its native id from that same private store; federation resolution and autosync still read
  the user's real Codex home. *Verify by* launch/resume/switch env-composition, profile-refresh,
  and home-provisioning tests. Real `codex-acp` honoring of `CODEX_HOME`, profile setup visibility,
  native resume, and the native CLI/app history boundary are external compatibility gates recorded
  under A7 (cf. TS-04.R21).
- **A18** (R45) — An opted-in `claude-acp` backend gains valid, previously
  unrepresented selectors from the user-level `model`, `availableModels`, and array or legacy-string
  `fallbackModel` settings at dashboard startup; alias labels are friendly and other labels preserve
  the selector. Existing entries are unchanged even when their map key differs from their provider
  string, the default is unchanged, removed source values remain in the catalog, and source values
  never gain inferred effort levels. A disabled flag, non-Claude backend, missing/malformed/wrong-shape
  file, invalid selector, duplicate selector, project/local/managed setting, private Claude cache,
  and environment-only model setting add nothing. *Verify by* focused config sync/persistence tests
  and `BackendsEditor` tests for the Claude-specific opt-in copy and restart timing.
- **A19** (R46) — A fresh backend catalog contains exactly the four Claude family
  aliases with generic family labels, the declared starter effort list and `medium` effort default,
  while `sonnet` remains the backend default and a pre-existing catalog
  remains byte-for-byte unchanged by seeding. The launch picker exposes all four without claiming
  their resolved versions or entitlements. *Verify by* seed/config tests and the onboarding/New
  Agent catalog fixtures.
- **A20** (R47) — A normal successful Claude/Codex source connection enables model
  autosync and immediately imports only into its target backend: Codex adds local-cache
  `visibility:"list"` models plus declared effort metadata, while Claude adds only valid explicit
  user-level configured selectors and no inferred effort. Existing entries/defaults and every other
  backend remain unchanged; absent/malformed local input reports zero additions without failing an
  otherwise valid connection; and UI/result copy makes no support or entitlement claim. A permitted
  unbound best-effort residue remains add-only and converges without duplication on retry. *Verify by*
  focused source-connect/model-sync server tests and Settings tests for both providers, target-only
  behavior, add-only/default preservation, zero-model success, residue, and retry.
- **A21** (R48) — A fake Claude adapter that writes a resource-exhaustion diagnostic and exits
  during initialize returns Claude/initialize recovery guidance without its raw stderr or the
  generic transport-close sentinel; a fake adapter that never answers initialize times out and is
  terminated; both leave no running handle. *Verify by* focused chat-runtime startup tests shared by
  launch and resume.

- **A23** (R50–R53) — A catalog declaring per-model `fast` validates and
  round trips; `fast: true` on a model under an `opencode-acp` backend fails with
  a named field and nothing is persisted; `GET /api/backends` reports the flag; New Agent offers a
  fast-mode control only for a declaring model, defaults it to off, and clears it on backend or
  model change; and `autosync_models` sets `fast` for a newly synced Codex model whose cache entry
  lists the `fast` speed tier while leaving an existing entry's declaration and the catalog default
  untouched. *Verify by* backend validation and config-handler tests, a Codex model-cache sync test
  covering an entry with and without the tier, `BackendsEditor.test.tsx`, and
  `NewAgentModal.test.tsx`.
- **A24** (R54, R55) — A chat launch requesting fast mode on a session
  that advertises the fast-mode option sends exactly one fast-mode setting call carrying the
  adapter's own option identifier and records the agent as running fast; a launch requesting it on a
  session that does **not** advertise the option sends no such call, still produces a running agent,
  and records its applied fast mode as off; a launch requesting nothing sends no call and runs at
  normal speed. No case fails the launch or leaves a partially registered agent. *Verify by*
  chat-runtime launch tests against `fakeacp` scenarios that do and do not advertise the option,
  asserting the exact outbound calls.
- **A26** (R57) — A chat launch choosing a model, an effort, and fast
  mode issues its session-configuration calls in the order model, effort, fast mode, each carrying
  the adapter's declared option identifier, and each omitted when the session does not advertise it;
  a launch that reorders them is caught by a test asserting the call sequence, not only the call set,
  because the adapter resets effort and fast capability when the model changes. An effort the session
  rejects still fails the launch while a fast mode it does not offer does not. *Verify by*
  chat-runtime launch tests asserting the ordered outbound calls against `fakeacp` scenarios that
  advertise all three, only some, and none.
- **A27** (R58) — A `codex-acp` chat launch, resume, and switch each
  deliver the selected model and effort as post-session configuration and send no model in the
  session-creation request; the resulting agent's recorded model and effort match what was selected
  rather than the adapter's reported default. A `claude-acp` launch and resume keep carrying their
  model through session metadata and also apply it through the advertised post-session model option,
  so loading a transcript on its prior model cannot override a same-backend model switch. *Verify
  by* runtime parameter tests pinning both adapters' composed calls, a `fakeacp` Codex scenario that
  reports a different default model than the one requested, and a Claude load-path regression that
  requires the selected model to be the first configuration call.
- **A25** (R52, R56) — A terminal launch requesting fast mode is rejected
  before any process starts; and a switch-runtime request neither accepts nor alters fast mode — an
  agent running fast that switches model within its backend is still running fast afterwards, and a
  switch body carrying a fast-mode field does not change it. *Verify by* launch validation tests and
  switch-runtime tests.
- **A29 — retired 2026-10-04:** Exact-version import refusal replaced by A40.

- **A30** (R60) — GET and successful PUT catalog responses report support for all
  registered types even with an empty catalog: Claude chat supports effort/fast, Claude terminal
  supports effort but not fast, Codex chat supports effort/fast, OpenCode and Antigravity chat support
  neither, and all non-Claude terminal interfaces are unavailable with both setting flags false.
  The response parses through the real browser schema; missing/null/malformed support for one
  interface leaves the catalog and other valid support entries usable, and differs from known
  all-false support. The actual UI PUT JSON excludes the response-only field even when given a
  response object; an external client's echoed field is ignored. A save does not persist metadata
  or change the catalog ETag merely because support metadata changed. The phone runtime-options projection
  retains its existing allowlisted fields. *Verify by* adapter-registry contract tests using this
  matrix as the oracle, HTTP serialization/client-schema tests, persistence/ETag tests and the
  existing phone projection regression.
- **A31** (R61, R63) — New Agent combines host terminal availability, adapter/interface
  support and model declarations, preserves default/reset behavior, and cannot submit stale optional
  settings while support is missing. Retry restores choices without overwriting unrelated input;
  ordinary chat without optional settings remains usable. The dashboard Switch runtime dialog
  uses the same Terminal support and preserves its selected target during missing-metadata retry.
  A backend that disables Terminal exposes the capability reason beside the Interface control,
  including when the backend change resets the selection to Chat.
  Existing A3 launch/resume/switch refusals still occur before spawning. *Verify by* New Agent and
  CardContextMenu component tests for host/support/model combinations and missing metadata,
  lifecycle gate tests, and a focused rendered New Agent/Terminal-switch check.
- **A32** (R62) — In Settings, a supported model can gain effort/fast declarations;
  changing its backend to OpenCode preserves and explains those now-unsupported values, offers
  explicit clearing, and permits a valid save after clearing. Changing back before clearing retains
  the values. An empty unsupported model cannot gain declarations through the controls. A support
  retry preserves unsaved model/env edits and does not persist response metadata. *Verify by*
  BackendsEditor/ModelRow tests covering type change, clear, failed save and missing metadata, plus
  a focused rendered edit→type change→repair→save journey.
- **A33 — retired 2026-10-03:** Unshipped local-recovery journey replaced by A37–A44.
- **A34 — retired 2026-10-03:** Unshipped automatic launch retry replaced by A41.
- **A35 — retired 2026-10-03:** Unshipped bundle-selection error cases replaced by A38/A41.
- **A36 — retired 2026-10-03:** Unshipped update-triggered reversion removed; A39 proves preservation.
- **A37** (R68, R70, R75) — In Installed mode, with old private provider dependencies and newer fake user
  CLIs, every process-start path selects the user CLI while the packaged adapter/Node stay managed.
  Replace a launcher/symlink while the dashboard stays open: the next start uses the replacement,
  the already-running process receives no signal, and resumed native identity/profile is unchanged.
  *Verify by* executable-marker integration tests across launch/resume/switch/rollback, clone,
  task/pipeline activation and wake, plus Claude terminal drivers and built-wrapper tests.
- **A38** (R72, R74, R76–R77) — Installed-mode model/backend/ambient overrides and discovery obey their
  precedence, including an invalid winning override. No provider invocation occurs during a catalog
  GET; timeout, large output, malformed version and unknown status remain bounded/unknown, while a
  known missing executable fails start before registration or stopping a switch's current runtime.
  *Verify by* resolver/probe unit tests, no-exec marker fixtures, HTTP/schema and lifecycle tests.
- **A39 — retired 2026-10-03:** Installed-only transition coverage replaced by A45.
- **A40** `(planned)` (R71–R72) — Codex cache 0.159.2 imports visible valid candidates when the
  provider is newer, older or unverified; no exact-version warning is shown. Disabled autosync adds
  nothing; malformed/missing caches remain non-blocking. Claude imports only configured selectors.
  Refresh adds models without changing selection/defaults and preserves a concurrently saved catalog.
  *Verify by* model-import, refresh API and New Agent/Settings tests plus a rendered provider-update
  →refresh→select-new-model journey. No provider/network model query is used by import.
- **A41 — retired 2026-10-03:** Installed-only recovery coverage replaced by A47.
- **A42** `(planned)` (R74) — Auth and credential checks for the same backend/model execute the
  same provider as chat/terminal, with the appropriate personal auth profile rather than Codex's
  private session store. Missing/status-unsupported cases do not masquerade as bad credentials.
  *Verify by* CLI/prober child-argv/env fixtures and an authorized real sign-in/readiness check.
- **A43** (R72, R74) — Real GET/PUT/refresh response JSON and browser schemas agree;
  metadata never persists or changes the editable catalog ETag, stale versions are not called
  current, a refresh rejected for a concurrent config change publishes no observation even to a
  concurrent GET, and no paths/env/probe operation become available through the phone route allowlist.
  *Verify by* serialization, metadata-free save, stale-probe and remote projection/allowlist tests.
- **A44 — retired 2026-10-03:** Broad cross-version matrix replaced by bounded A46/TS-06.R31.
- **A45** (R70, R75–R76) — An omitted mode uses Installed. Saving Bundle selects the
  current release's single provider in the child environment despite all executable override layers;
  stored overrides are unchanged and returning to Installed
  restores those overrides. Both sources use the same launch/auth/terminal resolver. Config/ETag,
  other backends, defaults, running agents and histories survive saves and app updates; selected
  Bundle uses the new release's bundle only when the dashboard runs that release. *Verify by*
  shared resolver marker tables, serialization/save tests and one Settings toggle journey, not a
  separate lifecycle suite per version. Source builds without a managed bundle fail truthfully.
- **A46** `(planned)` (R75, R78) — Real-provider evidence uses at most four combinations: each
  provider with its bundled CLI and one current stable installed CLI, fixed adapter/SDK/Node per
  provider. Exercise the finite smoke journey in TS-06.R31 and record exact versions/outcomes;
  reuse existing receipts for identical combinations. Missing evidence stays owed. No historical
  version matrix, every-model sweep or provider-version × skin cross-product is required.
- **A47** `(planned)` (R70, R77–R78) — Missing/old Installed, unavailable/old Bundle and known
  optional-capability failure preserve user input, name the correct repair and send no automatic
  prompt. Resume incompatibility preserves native identity. An adapter advertising Steer over an
  unsupported provider cannot expose a falsely usable control; failure still preserves the draft.
  *Verify by* focused protocol fixtures and shared UI supported/unavailable/error states, plus the
  capped recovery journey in TS-06.R31. No real old-provider download is needed for these fixtures.
- **A48** (R79) — A fake runtime that refuses a model switch, and one that reports
  success while keeping the previous model active, both leave the header and stored runtime on the
  active model; the refusal shows the provider's reason and no substitute model is sent. *Verify by*
  fake ACP runtime switch tests and the `ChatPanel` runtime-picker component test.

- **A49 (implemented 2026-11-12; normalization and disclosure component coverage; the
  desktop/phone browser journey across appearances owed)** (R80, R83) — Feed independently serialized provider-owned observations for
  five-hour only, weekly only, both, null percentages/reset times, non-subscription authentication,
  stale data and read failure. Only supplied windows display known values, and a weekly-only
  snapshot shows no 5-hour row or unknown 5-hour text; contexts/tokens and
  another backend/session cannot fill gaps or authorize a continuation. Inspect labels, local reset
  times and stale/failed/unavailable treatment. *Verify:* provider-boundary/API/projection/UI
  tests and a focused desktop/phone browser journey in all supported appearances, including
  keyboard disclosure/focus, long reset labels and the current header/context-meter composition.
- **A50 — retired 2026-11-11:** covered retired R81's unavailable snapshot; replaced by A52.
- **A51** (R82) — Clear (or whitespace-fill) a seeded backend's display name and Save: the response
  is a 400 field error on `backends.<id>.name`, `backends.json` is unchanged, the editor shows the
  error and keeps the other edits. *Verify:* `internal/server` PUT-backends handler test and
  `BackendsEditor.test.tsx`.
- **A52 (implemented 2026-11-12; fake-provider runtime and adapter contract coverage; both
  live receipts owed)** (R80, R83) — Against a fake of each provider, a session start, each turn end
  and a passed reset each produce exactly one read and fill both windows; an ordinary, task,
  pipeline and room turn sees no extra prompt, command, transcript event or owner transition.
  With two agents on one backend and routing, a turn ending on one updates the view of the idle
  and the stopped other; an agent on another backend, or on the same backend with different
  routing, is unaffected. Simultaneous turn ends make one read. With no running session nothing
  is started and the view ages. A non-subscription scope reads Unavailable, a failed read keeps
  the earlier values as stale with its reason, an unidentifiable window stays unknown, no Refresh
  control exists, and no excluded window, balance, plan or account field appears in the
  serialized projection. On packaged Claude and Codex, one bounded credentialed
  read each matches the provider's own usage display for window identity, percentage and reset
  instant. *Verify:* contract tests of each packaged adapter's read against the pinned bundle,
  runtime/API/projection tests, the A49 desktop/phone browser journey, and the two live receipts.
- **A68 (implemented 2026-12-20)** (R100) — On a desktop chat whose 5-hour window has less
  left, the header shows that share, its level colour and `5-hour · resets …` beside Context
  usage without adding a row. A lower Weekly share takes its place. A stale value reads as not
  current, and a snapshot with no known share reads Unavailable or Unknown. The panel opens
  from the summary with both windows, then closes on the summary, on Escape and on a press
  outside it, without a request. A narrow header keeps the heading row only. The phone
  disclosure is unchanged. A stopped chat at 1240 and 1280 px keeps Resume on the name's row.
  A reset passing between minute ticks ages the share at once. *Verify:*
  `SubscriptionQuotaDisclosure.test.tsx` and a working-tree desktop render at 1024, 1240,
  1280 and 1440 px.

- **A53** `(planned)` (R84) — In Settings, edit Claude while refreshing saved Codex. Then change
  Codex's executable choice and use **Save & check**. Verify the check uses the submitted choice
  and the Claude draft survives. Exercise validation failure, a check failure after saving, a
  late response after another edit, and a stale save from a second window. The result names the
  affected provider, reports what was saved and provides the relevant repair action. *Verify:*
  server concurrency and failure tests and a rendered keyboard Settings journey.

- **A54** `(planned)` (R85, FS-04.R63) — From a provider check error in onboarding and a typed
  provider launch error in New Agent, open the linked backend by keyboard. The Settings page
  selects Backends and focuses the intended backend. Repair it and return to the original form.
  Existing input survives and the provider feedback updates. A removed target shows a usable
  Backends list, and an unrelated launch error adds no provider repair link. *Verify:* browser
  journeys and focused error/route component coverage.

- **A55** (R86) — Check fresh setup and the backend picker, GET the catalog, and
  submit the removed type through both create and whole-catalog update. Confirm it is absent
  from choices, both writes fail validation and the saved catalog survives. Open an existing
  catalog containing only supported providers with a customized model and default. Verify its
  settings survive and exercise a supported chat launch. Repeat with the v0.27.0 seeded
  OpenHands row beside a customized default: reads, launch selection, Add backend and Settings
  Save keep the customized settings and the saved catalog drops the row. *Verified by*
  `TestRemovedOpenHandsTypeIsAbsentAndRejected`, `TestPreviousOpenHandsSeedKeepsSupportedCatalog`,
  `TestReadBackendsRejectsIncompleteDocument`, `TestValidateBackendsConfig_UnknownBackendType`,
  `TestLaunchSupportMatrix`, `TestOpenCodeChatE2E`, and the backend-type tests in
  `BackendStep.test.tsx` and `BackendsEditor.test.tsx`.

- **A56** `(planned)` (R87–R88) — On a Mac with a personally signed-in, pinned `agy`, add the
  backend and launch a chat with a non-default Gemini model. Check the effective model, persona,
  workspace, streamed reply and that a real scoped Chuck task result under ordinary approvals
  waits for approval, then settles once approved. Exercise an ordinary tool's allow,
  deny and cancellation paths, and confirm another server's tool stays under ordinary approvals.
  Stop, restart and resume. Verify the next turn uses the saved model, the agent and transcript
  retain their identity, and replay adds no duplicate history. Exercise a task or pipeline launch
  and the missing-binary, signed-out and refused-model recovery paths. Verify through native-provider
  acceptance and focused UI/API tests against [TS-04.R115–R117](../tech/TS-04-integration-protocols.md).

- **A57** `(planned)` (R89–R91) — With each refreshed packaged Claude and Codex adapter, run
  the existing launch, prompt, stream, permission allow/deny, question, scoped coordination,
  attachment, queued Send, Steer, quota and background/subagent journeys. Exercise Stop/resume,
  process failure and dashboard restart; verify input receipts, native identity, single-copy
  history, child activity and task/pipeline results. Recheck the affected automated contracts
  and record bounded credentialed runs with both the bundled provider and one current
  supported installed provider. Keep previously owed provider/device gates distinct from
  new evidence; do not count synthetic adapter output as credentialed proof.
- **A58** `(planned)` (R90–R91) — For each replaced delivery mechanism, verify the same
  effective settings, persona and workspace on fresh launch, native resume, clone/fork,
  backend switch, wake and task/pipeline start where applicable. Inspect the selected model,
  effort and Fast values before a prompt. Test refused and omitted setting readback, changed
  resume instructions, and instruction delivery across adapter restart. Race idle Steer with
  turn completion and verify exactly one acknowledged input owner. Exercise a prompt absorbed
  into background follow-up work and confirm it settles once. Verification combines focused
  deterministic real-adapter contracts with credentialed persona/settings checks.
- **A59** `(planned)` (R89, R91) — Upgrade a home with customized backends, an existing native
  conversation and recoverable input. Verify preserved choices and history, then exercise
  current-conversation Edit and chosen-message Fork, retaining a turn ending in tool output
  and editing the replacement again. Refuse an incompatible installed executable or failed
  native resume without replacing the conversation or replaying the input. Verify explicit
  source repair followed by retry and confirm unrelated backends remain usable. Use focused
  storage/runtime regressions, real-adapter boundary checks and bounded native-provider runs.

- **A60** (planned) (R92) — On a fresh Mac home select only Antigravity, sign in, choose a
non-default model and launch. Repeat on an upgraded home with a custom backend ID, aliases and
another default. Using recorded provider replies test missing binary, unknown auth, refused
settings, timeout, catalog edit during discovery, repeat import and model readback after resume.
Exercise the first-chat repair path and Settings with keyboard focus.

- **A61** (planned) (R93) — Qualify display on the selected executable with isolated provider
evidence and sanitized fixtures. Exercise group sharing, two groups, two account/route scopes
under one backend, count only, zero, absent reset, stale data, API-key and unsupported CLI.
Inspect the four surfaces and the shared API projection, including stopped chat with zero reads.
Render a long unbroken group label in desktop and phone details. The quota values and phone
Stop and composer controls remain within the viewport.
Switch confirmed model or account with a read in flight and assert the old allowance disappears.
Separately capture packaged signed-in terminal exhaustion and authoritative reset or a qualified
isolated check, then observe one continuation under the current work owner. Exercise chat, task,
task-backed stage, room and room-backed stage through restart, accepted and refused controls,
selection change, cancellation and late results. Assert the owner and actual dispatch count.
Unknown evidence stays held and ordinary approvals still apply.
Assert zero Resume and prompt calls for due stopped episodes without selection proof, including a
missing execution contract and a catalog provider-type change. A synthetic ready receipt for a
different provider, selection or recovery route, or with outstanding disposal, must grant no wake.

- **A62** (planned) (R94) — Exercise each operation independently in fixtures and issue a
separate packaged, signed-in Mac receipt for each enabled route on the identified ACP build
and provider scope. Each receipt verifies the native effect and failure semantics required by
TS-04.R132. An unsupported route stays unavailable. A fixture pass does not satisfy a packaged
gate.
  - Compare the UI/API action projection and direct requests on fresh start, stopped-chat
    Resume after executable replacement, and capability withdrawal. Include an advertisement
    without qualification, each route's missing prerequisite, old or foreign turn evidence,
    busy or owned work, and stale submissions. Assert zero history mutation, replacement
    prompts or child publication on refusal. Verify that a replaced stopped executable
    gives Resume guidance without starting a peer, and that a failed head leaves an
    independently qualified earlier fork available.
  - Run idle and stopped Clone and latest-reply Fork from here. Check the independent child ID,
    resumed child context, frozen setup, effective model and scoped approval behavior. Exercise
    a racing Send, failed and cancelled heads, identity echo, setup refusal and lost fork
    replies. Check source integrity and the candidate cleanup or reconciliation outcome.
  - Edit the first message with attachments. Verify the original starting context, retained
    attachments, one revised submission, and recovery of edited text after interrupted setup.
    Restart after a proved allocation and before commit. Verify attempt-scoped disposal of
    the private candidate, an intact source and draft, and zero replacement submissions.
  - Fork an earlier turn between distinguishable adjacent boundaries with identical displayed
    replies and a trailing tool result. Independently check retained and excluded native
    context. Inject cuts one turn early and one turn late and require zero child publication.
  - Rewind a later message on the same native session. Check files and prior tool effects in a
    disposable workspace before and after the operation. Interrupt just before and just after
    the cut, including full Chuck restart for running and stopped chats. Exercise definite
    refusal, incomplete, ambiguous and failed load, Stop, Cancel, late results and lost
    replacement acknowledgement. Verify unchanged, cut and unknown histories produce the
    specified recovery with respectively zero, at most one and zero replacement dispatches.

- **A63** (planned) (R95) — Require independent packaged signed-in receipts for fresh and native
activation, each matching the exact selection, route profile and effective model in TS-04.R133.
Pin a statement corrected later and verify the result sees the correction. Native qualification
also proves the branch contains the complete frozen boundary, including trailing tool results.
Exercise busy/stopped admission, bounded read-only retrieval or the qualified excerpt-only
profile, denied writes/dispatch, cancellation, lost allocation reply, restart and disposal
recovery. Confirm unchanged parent input, transcript, approvals, provider history and registration,
with no stray sessions and no publication by a superseded attempt. Verify any native-to-fresh
fallback waits for confirmed disposal and uses its own receipt. Fixture evidence supports the
implementation but cannot activate a production route.

- **A64** (planned) (R96) — In defensive fake-ACP integration, assert zero Steer RPCs on
  unqualified or withdrawn support while queued Send delivers. For qualified Steer, hold the
  idle and lost-reply barriers and check single consumption and the durable uncertain receipt.
  Assert zero Stop RPCs for stale, unknown, terminal or non-stoppable targets, including after
  Resume with a reused raw ID. Verify a qualified Stop's acceptance, single correlated terminal
  update, and refusal and missing-terminal feedback. Fail the terminal append and sync
  separately. Verify bounded failure feedback, the retained running state, and zero repeat
  Stop calls for the provider-reported terminal target. After a complete append with failed sync,
  desktop and paired-phone transcript reloads retain the running row until history recovery.
  Inspect desktop and phone waiting states
  and unavailable controls. Exercise question answer/cancel, attachment rejection, child
  replay/permissions, context/compaction and file reporting against validated frames. Verify
  a qualified prompt requests a report. Withdraw the offer while a prompt waits for the ACP
  write slot, then verify ordinary prompt delivery without the request, refusal of a delayed
  report from the previous turn, and ordinary file reference delivery.
  Interrupt scoped coordination at approval and after durable result commit but before reply
  or release. Across cancellation, restart and late old-owner callbacks, verify one settlement
  or explicit interruption, no duplicate wake or successor, correct dependent and room state,
  and preservation of unrelated private work on a borrowed agent. Hold an ordinary Antigravity
  report across approval or delayed tool delivery, cancel and release its task, then assign
  another task to the same borrowed runtime without changing the launch generation. Use the
  real scoped tool entry and shared acceptance path. A missing, stale or mismatched execution
  handle or originating turn must produce no task result, work-result registration, release
  intent or dependent effect. Also exercise a later turn of the same execution and cancellation
  after approval but before acceptance. A current report sent after ordinary approval settles
  exactly once even if repeated. Deny and cancel produce no result. An existing ordinary caller
  outside the qualified route can still report without an execution handle.
  For packaged signed-in acceptance, close A56 and separately trace real project skill
  invocation through mail, wake, ordinary approval, result, dependent stage and room
  participant/judge exchange, including an unrelated approval. Verify preservation of the
  originating ordinary report arguments through approval on the selected executable and
  ACP/MCP contract. Record native evidence separately
  for each optional operation on the selected executable and ACP contract, including the Steer
  idle and lost-reply behavior and targeted Stop address and terminal carrier where supported.
  Fixture and recorded-frame evidence verifies Chuck behavior. Each production control requires
  its own native qualification.

- **A65** (planned) (R97) — Through normal API and desktop entry points, exercise two backend
  items of the same type, missing/stale proof, changed executable or driver, omitted and saved
  driver selection, and an installed but unqualified driver. Verify unavailable controls and
  server refusal agree. Fixtures cover effective input mismatch, two concurrent registrations,
  early/late or foreign callbacks, native ID mismatch or omission, multiple invocations in one
  prompt, mailbox exclusion and one archive identity. Inject target refusal before source Stop,
  failures after registration, driver proof and persistence, failed rollback, and abrupt exit with
  a surviving descendant. Verify exact source restore, isolated cleanup, and recovery across
  restart without overlapping generations.

  On desktop, withdraw a selected terminal target from a refreshed catalog and verify
  Switch preserves the visible selection, withholds submission, and offers retry. With
  a missing terminal source item or failed initial catalog read, verify that desktop
  Resume and Switch withhold submission until source evidence is available. Check
  recovery using the saved driver and verify ordinary terminal and plain chat Resume.

  Activation requires packaged signed-in evidence on the exact provider/driver selection under
  TS-04.R135 for Launch with safe Stop and exit cleanup, Resume, chat-to-terminal Switch and
  terminal-to-chat Switch individually. Capture effective inputs, launch-only registration,
  ordinary approval wait and settlement, real turn reset and completion, native identity and
  archive recovery where applicable. For xterm verify bounded drain and complete fan-out through
  the Chuck PTY hub with zero and two viewers, plus detach. For tmux verify native output and
  reattach on an existing server. For iTerm2 verify the actual native view and exact cleanup.
  Verify detached observation and viewer behavior on the surface each driver provides, including
  concurrent views where supported. External drivers additionally require FS-07.A12. Fixtures and
  help output qualify no live operation. A missing receipt disables its operation and any route
  that depends on it.

- **A66** (planned) (R98) — Verify FS-08.A15 and TS-04.R136 using disposable personal/project
  trees, fake ACP and the defensive fixture matrix in the
  [native configuration change](../../ready-changes/antigravity-federation.md). Assert contained
  and bounded reads, transactional consent, current binding ownership, effective model and scope
  checks, native file preservation, and allowlisted serialized results and diagnostics.
  Separately, qualify installed Launch and Resume with packaged Chuck and an isolated signed-in
  home and workspace, for both inherited and overridden models. Record executable identity and
  route, actual user/project scope and precedence, effective model readback, and preservation of
  the original setup files during each operation. Bound native execution requires the applicable
  signed-in receipt. Fixtures qualify Chuck behavior only.

- **A67** (planned) (R99) — Use Chuck-owned dummy binaries, fake ACP and disposable release and
  home trees to verify source selection, failure and explicit repair across Settings checks, auth,
  model import, qualified usage, and ACP and terminal starts. Prove Installed default, sparse PATH
  behavior, and update, reuse and rollback with old and new manifests. Refuse unverified managed
  bytes even when Installed works. Preserve the Installed executable, updater settings and fake
  sign-in sentinels. Separately record target-specific distribution approval and exact-build
  updater and signed-in provider qualification under TS-04.R137 and TS-06.R38 before production
  enablement. A fixture result qualifies Chuck behavior only.

- **A69** (planned) (R101) — Put a mixed customized catalog through the new Settings save, the
  actual preceding Chuck release's startup and Settings read/save, and a restart into the new
  release. Use a disposable home with a database the tested predecessor can open. Exercise
  v0.29.0 and the immediate predecessor if different. Verify the incompatible-state rollback
  separately under FS-10.A16. While downgraded, edit an opted-in backend's models or overrides
  and a different backend. Check the downgrade disclosure, effective Installed, restored Bundled intent, and
  the complete catalog including edits and defaults. Exercise removal and recreation at the same
  ID, explicit return to Installed, stale writes and save failures at the persistence boundary.

- **A70 (planned)** (R102–R104) — Browser and API journeys cover first chat with neither CLI,
  one ready provider, bad override, sign-in, recheck, New Agent and successful launch. Check
  Settings, phone errors and CLI help/auth for stale bundle advice and path leakage. Replace
  bundle branches of A45–A47, A67/A69 and FS-04.A42 on delivery.
- **A71 (planned)** (R103) — Upgrade a customized installed catalog with omitted and explicit
  installed defaults. Check path precedence on launch, login, refresh and wake, unchanged files
  on startup, round-trip edits and native resume. API tests reject bundle writes without mutation.
- **A72 (planned)** (R104–R105) — With current adapters test old, unknown and updated CLI
  fixtures. Exercise unsupported flags, protocol, model/effort/Fast, permissions, native resume,
  Steer, clone, questions, background controls, child/file reports and quota where applicable.
  Include static advertisement contradicted by the CLI. Check UI and direct calls, retained
  input, no duplicate work, unchanged native identity, truthful availability and recovery on
  next start. Record real current installed-provider smoke results separately from fixtures.

- **A73 (planned)** (R106–R108) — In keyboard-driven desktop journeys, add an already
  signed-in backend and separately select a signed-out custom backend, sign in externally
  and check again. Verify advance notice, one import, announced result, preserved focus,
  folder and selection, and launch with a newly chosen model. Repeat checks and change
  models. Verify explicit repeat import adds nothing and removal survives ordinary reads.
  Test initially unknown status, manual entry and usable launch after discovery timeout.
  Change a confirmed sign-in to unknown and separately to signed out during import.
  Verify current guidance and that only the former can still return choices.

- **A74 (planned)** (R106–R108) — Replay issue #13 and malformed, mixed, partial and
  duplicate replies through the saved-backend API. Check aliases, defaults, provider
  environment, target isolation, check-only behavior and restart persistence. Race a
  catalog edit and switch targets during discovery. Drop the reply after saving and
  re-read before retry. Verify no chat, prompt or login. In signed-in Mac and WSL2
  checks compare imported IDs with the provider's list and launch a non-default choice.

- **A75** (R109) — Replay captured Antigravity model selection replies and
  vary the family, level and completeness. Verify ambiguous replies refuse
  launch and resume before any prompt. Exercise discovery, launch and native
  resume with a real isolated CLI under TS-06.R52. Verify both values after load.

## 6. Deviations & open decisions

- **Subscription views prepared/TBD (2026-10-10):** R80–R81/A49–A50 prepare both providers;
  the operator confirmed chat-header disclosure. Claude ACP 0.85.1 sends partial
  `usage_update._meta["_claude/rateLimit"]` change events but no passive paired-window snapshot.
  Its `/usage` can obtain full SDK data only as a queued conversation turn, rendered as Markdown.
  Codex ACP 2.1.1 keeps full rate-limit snapshots private; `/status` returns formatted text and
  `account/rateLimits/updated` emits no ACP update. Complete passive snapshot/read/refresh is TBD
  for both providers, rather than implemented by parsing commands or probing another account API.
  **Superseded 2026-11-11:** the operator approved reading each provider's own snapshot through
  its packaged adapter instead of waiting for ACP; R83/A52 replace R81/A50 and remain planned.
  The pinned live `SDKRateLimitInfo.utilization` and `resetsAt` declarations specify only numbers,
  not their units; percentages and time conversion require a provider/source receipt, not a guess
  based on magnitude. Full `/usage` utilization is explicitly 0..100 but is a different surface.

- **Installed-provider default and explicit bundle shipped 2026-10-04.** R68/R70–R72/R74–R77:
  one resolver selects each backend's Installed or Bundle provider for every process start,
  terminal, readiness and sign-in; Settings owns the choice, executable path and Refresh provider;
  New Agent reports the saved next-start provider. Onboarding rechecks readiness through its
  existing Validate & Continue save rather than a separate Refresh provider button (review note).
  The TS-04.R77 audit found no actionable provider dependency; R78 stays planned until the capped
  TS-06.R31 smoke exercises Steer on an installed Claude Code. A37/A38/A43/A45 are met by automated
  tests; A40/A42/A46/A47 still owe their rendered journeys or authorized credentialed runs. No cross-version compatibility receipt is implied by
  the historical audit.

- **Bounded launch-support projection shipped 2026-09-29.** R60–R63 and A30–A32 cover the
  adapter-support projection, New Agent, Settings and the existing Terminal-switch control. A Settings
  model row holding an unsupported declaration opens itself so the reason and clear action stay in
  view. Existing model discovery, live-session controls, queueing, permissions, resume/replacement
  eligibility and the restricted phone catalog are unchanged. Credentialed provider gates are not
  satisfied by this metadata change.

- **Claude configured-model sync is deliberately not full discovery (R45).** Claude exposes
  no stable local full-catalog contract equivalent to Codex's cache. The planned sync therefore
  reads only explicit user-level settings, does not scan the executable or private account caches,
  does not inspect environment values, and does not issue a network, credential, adapter, or session
  probe. Imported selectors can still be unavailable for the installed version, provider, or
  account; launch remains the authoritative compatibility check. Project, local, and managed values
  stay project/policy-scoped instead of leaking into the global backend catalog.
- **Effort levels are declared, not discovered, for Claude.** Codex publishes its per-model levels
  in the cache `autosync_models` already reads, so R38 can fill them. Claude reports its levels only
  through the running adapter's session config options, so a Claude model's levels are hand-declared
  and can drift from what the installed CLI accepts; R42 then rejects a level Chuck believes is
  valid only after the person edits the catalog. Discovering Claude levels at launch would require a
  probe with no offline equivalent and is deliberately out of scope.
- **Claude chat effort has a brief post-creation window (R40).** Between session creation and the
  effort call the native session exists at the CLI's own level. Chuck sends no prompt in that
  window and tears the agent down if the call fails, so no turn ever runs at an unchosen level, but
  the launch cost of a failed effort application is one spawned-then-stopped process.
- **OpenCode live acceptance is gated (A6).** Its binary/ACP command, native
  `session/load`, exact permission keys, and HTTP MCP
  acceptance are based on adapter contracts plus fake ACP tests, not a recorded authenticated run.
  Its top-level `systemPrompt` and `model` are outside the ACP
  session-request schema; the two pinned adapters Chuck did check strip such members, and
  whether this CLI's own decoder does is unverified because it is not installed. Treat that
  delivery as unproven rather than working — it is the exact shape BR-1 took — and do not remove
  the members before the live check establishes the real mechanism (TS-04.R47, TS-04.R54).
- **Executable overrides validate but do not launch.** Credential probes honor `OPENCODE_PATH`;
  the adapter currently executes bare `opencode`. A CLI outside the
  server PATH can therefore probe successfully and still fail launch.
- **Credential probes are best-effort and storage/version-sensitive.** OpenCode infers
  login from a fixed default file, while Claude parses CLI text. Alternate platform paths,
  stale files, or changed/localized CLI output can yield a misleading result; launch remains the
  authoritative check.
- **OpenCode startup diagnostics remain weak.** Its missing executable or rejected
  optional flags still lack provider-specific installation and compatibility guidance; R48 closes
  the reported Claude startup boundary only.
- **Official Claude adapter acceptance remains credential-gated.** Automated tests pin the ACP v1
  boundary and session metadata, but an authenticated streamed turn/resume/MCP run against the
  exact packaged version is still required before release compatibility is claimed.
- **Codex role delivery remains credential-gated.** Automated tests pin the documented
  `CODEX_CONFIG` overlay used by the installed adapter, but A7 must still confirm role adherence on
  a real new turn and native resume.
- **Model/API compatibility remains partial.** Codex model import is best-effort candidate discovery
  (R71); probing an executable during configuration reads would add side effects. The ACP adapter may ignore
  Chuck's requested model in favor of its own identifiers, and older endpoints do not yet share
  one error envelope.

## 7. Traceability

- **Antigravity model import (R106–R108):** `internal/backend/providerexec/antigravity.go`,
  `internal/server/provider_refresh.go`, `internal/config/modelautosync.go`,
  `ui/src/features/onboarding/FirstChatSetup.tsx` and
  `ui/src/features/settings/BackendsEditor.tsx`. See TS-03.R100 and TS-04.R150.
- **Catalog/validation/seeds:** `internal/config/types.go`, `internal/config/validate.go`,
  `internal/config/seed.go`, `internal/server/config_handlers.go`.
- **Model autosync (R28/R45):** `internal/config/codexmodels.go` (`ReadCodexModelCatalog`,
  `syncCodexModels`), `internal/config/claudemodels.go` (`ReadClaudeConfiguredModels`,
  `syncClaudeModels`, `ClaudeSettingsPath`), and `internal/config/modelautosync.go` (the shared
  add-only `syncModels` merge and combined `Store.AutoSyncBackends`); invoked from `resolveConfig`
  in `internal/cli/dashboard.go`. Fresh Claude family aliases seed in `internal/config/seed.go` (R46).
- **Adapters/credentials:** `internal/backend/adapter.go`, `internal/backend/credcheck/`;
  the official Claude executable and delegated auth probe are pinned by
  `TestClaudeAdapterUsesOfficialBinary` and `TestClaudeProberRetriesWithoutNoColor`;
  provider-native readiness lives in `credcheck/native.go` over the shared
  `internal/backend/providerauth` command table (R34), covered by
  `TestCodexProberAcceptsNativeLoginWithoutAPIKey`,
  `TestCodexProberFallsBackToAPIKeyWhenNotSignedIn`, and
  `TestClassifyNativeOutputPrefersTheNegative`; seeded defaults by
  `TestSeededBackendDefaultsAreCurrentAndNeverRewritten` (R33);
  `internal/runtime/chat.go` (adapter consumption, Codex config-overlay composition, and shared ACP
  permission gate).
- **Capability/composition:** `internal/server/terminal.go`, `launch.go`, `resume.go`, `switch.go`.
- **Codex isolated profile (R43/R44):** final `CODEX_HOME` child override composed in
  `internal/server/{launch,resume,switch}.go`, one-way profile refresh under `internal/config`, spawn
  application in `internal/runtime/chat.go`; Chuck's own-home reads stay in
  `internal/server/config_sources.go` and `internal/config/codexmodels.go` (see TS-04.R20/R21).
- **UI:** `ui/src/schemas/backends.ts`, `ui/src/lib/backendTypes.ts`,
  `ui/src/lib/providerRuntime.ts`, `ui/src/features/settings/ProviderSection.tsx`,
  `ui/src/features/settings/BackendsEditor.tsx`,
  `ui/src/features/onboarding/steps/BackendStep.tsx`,
  `ui/src/features/launch/NewAgentModal.tsx`.
- **Regression anchors:** `internal/backend/adapter_test.go`,
  `internal/backend/credcheck/credcheck_test.go`, `internal/runtime/chat_test.go`,
  `internal/server/switch_test.go`, backend config handler tests, and the UI tests above.
- **Connected model import (R47/A20):** `internal/config/modelautosync.go`
  (`ImportConfiguredModels`, shared `addModels`) driven from
  `internal/server/config_sources.go` (`persistBinding`); pinned by
  `internal/config/backendcreate_test.go` and `internal/server/backend_create_test.go`.
- **Managed ACP refresh (R89–R91/A57–A59):** implemented through TS-04.R119–R122 and TS-06.R37
  (see their traceability); credentialed A57–A59 runs remain in `docs/features/ACCEPTANCE-GATES.md`.
