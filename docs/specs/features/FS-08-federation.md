# FS-08 — Configuration federation

**Status:** Partial
**Code:** `internal/config/sources.go`, `internal/configsource/`, `internal/server/config_sources.go`, `ui/src/features/settings/ConfigSourcePanel.tsx`, `ui/src/features/onboarding/steps/SourceStep.tsx` · **Journeys:** J2, J9
**Absorbed:** exact Phase 7.5–7.8 mapping in the [phase archive manifest](../../archive/phases/README.md)

## 1. Purpose

Configuration federation lets a Chuck Claude or Codex backend use the user's existing native
CLI setup without Chuck writing to that native source. Native files remain authoritative;
Chuck stores an explicit binding, optional model/effort overrides, approved roots, and redacted
provenance. Codex session isolation additionally creates a private runtime profile from that source
for the Codex child only (R32). The feature covers discovery, preview and consent, linked/mirrored
operation, freshness, launch/resume semantics, and the Settings/onboarding experience.

Federation is optional. An unbound backend continues to use `backends.json` exactly as described by
FS-04 and FS-09. OpenCode does not participate. R38–R42 specify the Antigravity extension
to the shipped provider rules.

## 2. Behavior

### Discovery, preview, and consent

- **R1** — Configuration-source bindings use `claude-code` for `claude-acp`, `codex` for
  `codex-acp`, and `antigravity` for `antigravity-acp` under R38–R42. A provider/backend mismatch
  is rejected.
- **R2** — `GET /api/config-sources` returns redacted discovery candidates and active bindings.
  `project` is optional: omitted it describes the backend-global surface, and an explicit
  `?project=<id>` retains the project-scoped view. Standard discovery examines
  `~/.claude/settings.json` for Claude and `${CODEX_HOME:-~/.codex}/config.toml` for Codex.
  Discovery alone grants no read authority and persists nothing.
- **R3** — For Claude and Codex, `POST /api/config-sources/preview` accepts a provider, mode, optional claims, an optional
  project, and either `root:"auto"` or an explicit root. It resolves read-only and returns an
  effective view, a report, and an opaque preview token expiring after ten minutes. An omitted
  project resolves only the provider's user-level source; the resulting binding is backend-global
  either way. The supported claims are `launch_defaults`, `model_catalog`, and `setup`.
- **R4** — The Claude and Codex preview report contains paths/scopes/kinds read, skipped paths with reasons, unknown
  key names classified as native pass-through, fingerprints, approved roots, warnings, and a
  source digest. The effective view may contain model, fallback model, effort, verbosity, provider,
  configured models, setup-asset metadata, environment-key names, native MCP server ids, and
  per-field provenance. It never contains source-file contents, credential values, headers, auth
  stores, or literal environment values.
- **R5** — For Claude and Codex, `PUT /api/config-sources/{backend_id}` accepts only a one-use preview token plus optional
  model/effort overrides. The server reconstructs the provider, mode, paths, profile, claims, and
  approved roots from the token rather than trusting new client paths. It rejects an unknown,
  spent, or expired token and rejects a source whose digest changed after preview. It validates the
  named backend before consuming the token, so an invalid or unsaved backend does not spend consent.
- **R6** — Every source read is constrained to a canonical root the user approved during preview,
  plus the currently selected project's canonical root. A symlink that resolves outside those
  roots produces `approval_required`; Chuck never silently expands the approved boundary.
- **R7** — Preview, resolve, refresh, bind, and unbind never write a native source file. The stored
  `config-sources.json` manifest and any Chuck cache live beneath `CHUCK_HOME` with
  owner-only permissions.

### Binding modes and effective view

- **R8** — Two binding modes ship. In `linked` mode the native tree is read directly and remains
  authoritative. In `mirrored` mode the same authority rule applies, but Chuck also maintains
  an owner-only redacted cache as disposable compatibility/display state. Cache failure never
  changes source authority or makes a stale launch valid.
- **R9** `(planned)` — Detached import is the only mode in which Chuck would materialize and
  own a copy. It is not shipped: `DELETE ...?detach=true` returns `501 not_implemented`, and the UI
  labels detached import/copy unavailable. Plain unbind (`detach=false`) is supported.
- **R10** — A binding may explicitly override `model` and `effort`. Empty/reset values mean inherit.
  Settings identifies a Chuck override versus an inherited native value and provides
  **Apply override** and **Reset to inherit** actions.
- **R11** — Claude resolution recognizes user, project, local, and managed settings; inventories
  `CLAUDE.md` imports plus user/project rules, skills, agents, hooks, plugins, and MCP declarations.
  Managed settings are applied after ordinary native layers and Chuck overrides, so managed
  policy remains authoritative.
- **R12** — Codex resolution recognizes user configuration, an explicitly selected profile, and a
  trusted project's `.codex/config.toml`; it inventories `AGENTS.md`, user/project skills and
  agents, and declared rules, hooks, plugins, MCP servers, and configured model catalog entries.
  Untrusted project configuration is reported as skipped rather than applied.
- **R13** — Setup assets are inventory/reference metadata only (`path`, scope, kind, fingerprint,
  status, detachability). Chuck does not translate Claude setup into Codex setup, copy it, or
  claim that a configured model is enabled for the user's account. The private Codex runtime-profile
  refresh in R32 is the narrow exception: it reproduces the user's Codex setup for an isolated
  `codex-acp` child without writing back to the source.
- **R14** — Unknown native keys remain owned by the CLI and are reported as `native_passthrough`;
  unsupported content is never rewritten or presented as successfully imported.

### Freshness and launch semantics

- **R15** — A successful resolution installs an immutable per-backend/per-project generation.
  File-system events are debounced, a 30-second sweep recovers missed events, and
  `config_source_update` SSE announces only a materially changed effective view, health, or stale
  state, carrying the generation and changed high-level fields so the UI can invalidate its
  project-scoped source query. An unchanged successful sweep installs its fresh generation without
  publishing or forcing mounted clients to refetch.
- **R16** — Every new launch synchronously resolves the source again. A prior last-known-good view
  may remain visible, but `source_invalid`, missing/unapproved content, or another failed fresh
  resolution blocks the dependent launch; stale cache is never used as launch input.
- **R17** — For a bound launch, an explicit launch model wins over a stored source override. If no
  explicit model exists, a source override is used. If neither exists, Chuck omits the model
  from the ACP request so the native CLI selects its own default rather than receiving a guessed
  Chuck model.
- **R31** — The stored effort override in R10 becomes launch input rather than display
  state only: for a bound launch, an explicit launch effort wins over the stored source override,
  which in turn wins over the model's declared default, and if none exists Chuck omits effort so
  the native CLI selects its own. This is the same precedence R17 already applies to the model, and
  the resolved level is subject to the declared-capability rejection in FS-09.R42. Settings continues
  to show whether the effective effort is a Chuck override or inherited from the native source.
- **R18** — A bound launch freezes a redacted versioned object in the session snapshot: backend,
  provider, profile, mode, requested/resolved high-level values, source digest/fingerprints, and
  whether the model was natively inherited. No secret values are frozen.
- **R19** — Resume and runtime switch use that frozen federation object by default. A resume request
  with `config_refresh:true` explicitly resolves the current source and freezes the new result.
  Source changes never hot-mutate an already running agent.
  An explicit backend/model switch records `current_model_explicit:true` separately from the
  original `native_inherited` provenance. Subsequent Resume and identity-preserving switches send
  that explicit model; only explicit configuration refresh replaces this current-choice flag.
- **R20** — Chuck passes the real project working directory and native user home through to the
  CLI, allowing provider-native project instructions and setup to remain discoverable without
  Chuck copying them. The isolated Codex child is the exception in R32: it receives a
  refreshed private profile rather than the personal `CODEX_HOME`.
- **R21** — A native declaration named `chuck-messaging` conflicts with Chuck's reserved
  per-session messaging MCP id. Launch fails `409 source_conflict`; neither declaration is silently
  overwritten.
- **R32** — Codex session isolation (FS-09.R43/R44) gives each `codex-acp` child one
  Chuck-owned `CODEX_HOME`. Immediately before each launch, resume, or switch, Chuck makes a
  one-way, owner-only managed mirror of the effective personal Codex setup in that profile: native
  configuration, authentication, skills, agents, rules, plugins, and MCP setup are available to the
  child, while session/history data remains private to Chuck. Source changes and removals take
  effect at the next child start; a rejected refresh keeps the previous private setup and does not
  stop a working runtime; running children are not hot-mutated. The mirror never creates a
  source symlink or writes to the source tree. This is internal execution setup, not the user-facing
  detached-import mode in R9, and does not change source authority, preview, consent, or provenance.

- **R33** — Saving the complete backend catalog removes any configuration-source binding whose
  backend was removed or no longer supports that binding's provider, and drops its derived
  generations. Settings does not offer source-link actions for a backend whose id is still a local
  draft; a backend added through TS-03.R23's item-scoped create is durable on creation and therefore
  offers them immediately. These rules prevent a draft id or orphaned binding from blocking later
  source links.

- **R34** — The normal Claude/Codex native-configuration path supersedes R23's
  project-selected Settings interaction with one explicit **Use my Claude Code configuration** or
  **Use my Codex configuration** action. For an existing compatible backend, the action performs
  standard auto-discovery, read-only preview/consent, and a `linked` bind as one visible operation.
  TS-03.R23's **Create and use my configuration** first makes its new backend durable under R33 and
  then invokes this same operation. The connection has no project, root, profile, claim-set, or mode
  chooser and works without any configured/default project. It resolves only the provider's
  user-level source while connecting; the backend-global binding still resolves the launched agent's
  actual project later under R12/R16/R20. R2/R3 remain the compatible explicit-project API form.

  Before activation, the action explains that Chuck reads native setup without copying or
  modifying it. Success replaces the action with concise global bound status and the existing
  effective-view, provenance, overrides, refresh, and unlink controls, enables continuing model
  sync, and runs FS-09.R47's immediate target-only provider import. A discovery, preview, consent,
  validation, or bind failure leaves no new binding and gives a specific repair/retry action; when
  this follows item-scoped creation, the valid backend remains saved and unbound. The normal flow is
  Linked only: it never presents `mirrored` as recovery because that mode uses the same source
  resolution and only adds a post-success cache. Existing mirrored bindings continue to render and
  explicit mode-accepting API callers remain compatible under R8. Detached import remains unavailable
  under R9. R34 has shipped and now supersedes R23's normal Settings interaction.

### User experience

- **R22** — First-run onboarding contains an optional, always-skippable source step after project
  creation. It reuses the Settings source panel for the backend selected earlier. OpenCode and
  Antigravity show an explanation and continue without federation controls.
- **R23 — superseded 2026-08-02 by R34:** Settings previously exposed a project selector, an
  explicit discover/preview step, and a Linked-or-Mirrored choice. R34's single connection action
  replaces that interaction. The bound-source presentation this item describes is unchanged and
  still current: mode, root, health/staleness, model/effort provenance, configured models with a
  “not an entitlement check” note, setup inventory, override controls, refresh/load-effective-view,
  and unlink. Federation remains exposed only for Claude/Codex backends.
- **R24** — The UI renders paths, field names, scope, status, and configured environment-key names,
  but never renders source contents or secret values. A stale/invalid/approval-required source
  shows a repair message offering refresh after correction or unlink.

- **R35 (shipped 2026-09-26) — Unimplemented detached-copy actions leave the UI.** Settings and onboarding
  render neither **Import detached copy (unavailable)** nor **Detach copy (unavailable)**. This
  supersedes only R9's requirement to display unavailable actions; detached import remains
  unimplemented, its API continues to refuse it, and ordinary unlink and existing mirrored
  bindings remain supported. Removing these controls grants no new configuration authority.
- **R36 (shipped 2026-09-26) — Onboarding exposes the existing connection without the full editor.** For a
  compatible backend, the optional source step initially shows R34's provider-specific connection
  action, its existing read-only consequence, current connection/health state, and Continue.
  **Details** reveals the existing source inspection and editing controls on demand. Connection
  errors, required consent, and stale/invalid-source repair actions are visible without opening
  Details; closing it does not discard values or hide a pending operation. The action uses the same
  discovery, preview, consent, Linked binding, target-only import and retry behavior as Settings.
  Settings retains its full editor. FS-04.R49 replaces R22's unsupported-provider explanation step
  with direct advancement to Launch. No connection is made merely by entering or skipping the step.

**R37 — Resolution provenance must match a realizable child setup.** TS-07.R19
separates the selected setup, existing personal authentication origin and private native session
home. Binding/preview remains read-only; it does not grant a new authentication or native-home
migration. A launch supports the current native personal setup path and documented overrides;
distinct arbitrary roots/nonempty selected profiles without a verified setup-only delivery contract
fail `422 source_invalid` before registration or teardown, while the binding remains inspectable
and repairable. Do not copy a selected root's credentials or silently substitute the ambient setup.
Normal resume uses a persisted effective model choice, not the catalogue label; explicit empty
model reset means native inheritance for a bound source, and empty effort reset falls through
the existing effort precedence/default. This correction does not implement arbitrary setup mirroring.

- **R38** — For a saved `antigravity-acp` backend, Settings and optional onboarding
  offer **Preview native configuration**. This explicit action authorizes one read-only assessment
  of the displayed personal scope and any expressly selected API project scope. Discovery,
  opening the panel, and advancing or skipping onboarding do not inventory source files. The
  ordinary preview is user-only and works without a configured project. Inspect the scope,
  configured values and skipped fields before selecting **Connect**. Connect uses the displayed
  preview's one-use token and stores a backend-global binding. It leaves model sync and the
  catalog alone. A changed selection, source or trust scope requires a new preview. Canceling or
  abandoning preview leaves the current binding as it was. Antigravity's ordinary UI uses Linked.
  Connect re-approves the source even when its scope and contents are identical. Deleting or
  retargeting the saved backend invalidates its pending preview, including when a replacement
  reuses its ID and provider. Show the changed-target refusal and require a new preview.
  On a current binding, **Apply model override** saves the chosen model and **Reset to native**
  clears it. These edits require neither Preview nor Connect. They preserve the source approval
  and the frozen choice for ordinary Resume. Re-approval preserves any existing model override,
  renews source approval, and requires **Resume with latest setup** for sessions frozen under
  the prior approval. A stale edit refuses and asks the operator to reload the current binding.
- **R39** — A bound Antigravity start chooses the explicit provider model ID selected
  for that start, then a nonempty binding model override, then native inheritance with no model
  override sent. Reset clears the binding override for subsequent fresh starts. A bound start
  reports the model only after confirmation from its own ACP session. For desktop **New Agent**
  on a bound Antigravity chat backend, the Model picker defaults to **Use connected configuration**.
  It indicates when a saved override applies and otherwise indicates native inheritance. The
  operator can deliberately choose any eligible catalog entry, including the catalog default, or
  return to the connected choice. New Agent waits for a successful binding lookup before
  submitting an Antigravity chat launch and offers retry after a failed lookup.
  A catalog refresh alone does not turn the connected choice
  into a catalog selection or discard an eligible deliberate choice. If the displayed binding
  changes before submission is admitted, show a refusal, retain unrelated form input, and let the
  operator retry with current setup. An ambiguous or unavailable configured native model blocks
  inheritance with safe repair guidance. A fresh provider default is accepted only when the
  native model is unset. Ordinary Resume and same-identity Switch keep the frozen effective
  model and setup, subject to revalidating that the child can still use them.
  An explicit model selection for the continuation changes the
  model and preserves the setup. **Resume with latest setup** explicitly resolves the current
  selection at the saved working directory and replaces the frozen selection only after a
  successful start. When unlinked, this action uses the ordinary catalog selection. Ordinary
  continuation of a previously bound session whose approval or setup is no longer valid refuses
  with repair guidance. New, unbound chat uses the ordinary catalog path.
- **R40** — A project layer requires its own proved Antigravity CLI trust and scope.
  Untrusted or unknown project layers are skipped. Bound execution may proceed with personal
  setup alone only when the selected ACP route is proved to exclude those layers. Missing or
  changed setup proof blocks the affected start and keeps the source inspectable. Bound execution
  requires the signed-in qualification in FS-09.A66. Source connection grants no sign-in,
  permission change, trust change or native file write authority.
- **R41** — Preview and refresh show the same allowlisted source report. Distinguish
  configured values, Chuck overrides, confirmed effective values, and unknown values. Show safe
  field scope, provenance, skipped or unsupported reasons, and health with a repair action.
  Offer only overrides with verified session delivery for that field. An effort override is
  unavailable in this change. Native passthrough does not establish that an asset ran or that a
  configured model is available to the account. Existing phone authorization and field policy apply.

## 3. States & transitions

- **R25** — An unbound backend uses `backends.json`. Preview leaves it unbound. A successful token
  consumption moves it to bound/healthy or bound/stale-invalid if the post-persist fresh resolve
  fails; the persisted binding remains visible so the user can repair or unlink it.
- **R26** — A healthy generation has `health:"ok"`, `stale:false`. A failed later resolution keeps
  the last-known-good display generation but changes health to `source_invalid` or
  `approval_required` and sets `stale:true`. A successful refresh creates a new healthy generation.
- **R27** — Unlink deletes the binding, drops its in-memory generations, returns `204`, and restores
  ordinary `backends.json` behavior for future launches. It does not modify native files or running
  sessions.
- **R42** — Antigravity refresh and watch results belong to the binding and scope they
  resolved, in refresh order. A failed first resolve shows a repairable stale binding even without
  an earlier good view. A later failure may keep the prior redacted view marked stale. Only the
  current owner can publish a result. Unlink or replacement retires the old view, and a late
  success or failure cannot restore it. New launches use the current binding or catalog. Running
  sessions keep their admitted setup and model.

## 4. Edge cases & errors

- **R28** — Unknown provider/mode/project/backend, provider/backend mismatch, invalid claims,
  non-canonical paths, invalid profiles, or malformed JSON/TOML fail with a structured error and do
  not expose raw source values.
- **R29** — Source errors map to stable codes: missing source/binding → `404 source_not_found`;
  digest changed → `409 source_changed`; reserved MCP id → `409 source_conflict`; expired/unapproved
  consent → `409 approval_required`; malformed/invalid source → `422 source_invalid`.
- **R30** — Empty lists in source API responses are arrays rather than `null`; source reports are
  deterministic enough for digest/fingerprint comparison and UI rendering.

## 5. Acceptance criteria

- **A1** (R1–R7) — Preview and token-confirmed binding are read-only, provider/backend checked,
  owner-only on disk, and reject expired/spent/TOCTOU tokens. *Verified by*
  `TestConfigSourcePreviewBindRefreshDelete`, `TestConfigSourceTOCTOURejectedAtBind`,
  `TestPreviewTokenExpiry`, `TestBindingDoesNotWriteSource`, and `TestConfigSourcesRoundTripAndOwnerOnlyAtomicWrite`.
- **A2** (R4, R6, R11–R14, R24) — Claude and Codex fixture trees resolve precedence, provenance,
  inventory, project trust and symlink boundaries without returning secret sentinels. *Verified by*
  `TestClaudeResolverPrecedence`, `TestClaudeResolverReadOnlyAndRedacted`,
  `TestCodexResolverPrecedence`, `TestCodexResolverSkipsUntrustedProject`,
  `TestResolverNeverReturnsSecrets`, and the two unapproved-symlink tests.
- **A3** (R8, R15–R16, R25–R27) — Mirrored cache is redacted, watcher/sweep recover external
  changes, invalid sources retain display state but block launch, refresh heals, and unlink returns
  to unbound behavior. *Verified by* `TestMirroredCacheIsRedactedAndOwnerOnly`,
  `TestWatchReresolvesOnFilesystemEvent`, `TestSweepRecoversMissedEvent`,
  `TestResolveFreshInvalidSourceBlocksButKeepsLastKnownGood`, and
  `TestComposeLaunchBlocksInvalidSource`.
- **A4** (R10, R17–R21) — Launch precedence, native model inheritance, frozen redacted provenance,
  frozen resume, explicit model override, and the reserved MCP collision are pinned. *Verified by*
  `TestComposeLaunchFreezesFederationConfig`, `TestComposeLaunchExplicitModelOverridesSource`,
  `TestComposeResumeSpecCarriesFrozenLaunchConfig`, and
  `TestComposeLaunchRejectsReservedMCPCollision`.
- **A5** (R22–R24) — Onboarding is optional/provider-aware and Settings supports both binding modes,
  provenance/inventory, overrides/reset, refresh, repair and unlink without rendering contents.
  *Verified by* `SourceStep.test.tsx` and `ConfigSourcePanel.test.tsx`.
- **A6** (R9) — Detached materialization is visibly unavailable rather than silently degrading to
  unlink. *Verified by* `TestConfigSourceDetachNotImplemented` and the disabled detached controls in
  `ConfigSourcePanel.test.tsx`.
- **A7** `(GATED — real CLI credentials; Phase 7.8)` — Against pinned authenticated Claude Code and
  Codex CLIs with disposable homes/projects, verify native model/effort precedence, project
  instructions, skills/agents/MCP visibility, settings reload boundaries, Codex home/trust
  behavior, read-only operation, and redaction. Until recorded, fixture-backed resolver and launch
  behavior is shipped but live native-pass-through compatibility is not claimed.

- **A8** (R31) — A bound backend whose source or override supplies an effort launches at
  that level; an explicit launch effort overrides it; neither present falls through to the model's
  declared default and then to an omitted effort; and an override the selected model does not
  declare is rejected before any process starts. *Verify by* launch-composition tests alongside
  `TestComposeLaunchExplicitModelOverridesSource` and the FS-09.A15 rejection tests.
- **A9** (R32) — A fixture personal Codex setup appears in the isolated child profile on
  launch, an edit/addition/removal appears at its next process start, and no personal session/index
  data or writable symlink enters that profile. The normal resolver still reads the personal source,
  while a pinned credentialed Codex child confirms skills, agents, plugins, rules, and MCP setup are
  visible from the isolated profile. *Verify by* profile-refresh tests and FS-09.A17's gated live
  check.
- **A10** (R33) — Settings requires a new backend to be saved before it exposes source-link
  actions; a catalog save removes bindings for deleted or provider-retargeted backends while
  preserving compatible bindings. *Verify by* `ConfigSourcePanel.test.tsx` and
  `TestPutBackendsPrunesRemovedOrRetargetedSourceBindings`.
- **A11** (R34, FS-04.R40, FS-09.R47) — With no projects or default project configured,
  a saved Claude or Codex backend connects through one read-only, project-free Linked action and a
  new one can do the same through **Create and use my configuration**. Success exposes one global
  binding, enables sync, immediately imports only into the target backend, and invalidates/refetches
  both global source state and the authoritative backend catalog. Discovery/preview/consent/bind or
  returned persistence failure is visible and retryable and creates no binding; after item-scoped
  creation it leaves the valid backend saved and unbound. The normal UI never offers Mirrored as a
  fallback, while an existing mirrored binding still renders and explicit API use remains compatible.
  *Verify by* Settings/onboarding component tests and server integrations for zero-project connection,
  create-only/create-and-connect, saved-unbound failure and retry, dirty-draft preservation,
  provider-specific target-only import, global query/SSE invalidation, and mirrored compatibility.

- **A12 (shipped 2026-09-26)** (R35) — Settings and onboarding, for unbound and bound backends, contain no
  detached-import/copy action; ordinary unlink, existing mirrored status and the detached API's
  refusal are unchanged. *Verify by* configuration-source component tests and existing API tests.
- **A13 (shipped 2026-09-26)** (R36) — An experienced operator connects an existing native configuration
  without opening Details, inspects it through Details, and continues. Tests cover existing binding,
  discovery/bind failure, consent, retry and collapse during a pending operation; they assert the
  same requests as Settings, no duplicate mutation, no hidden repair state and no write when skipped.
  *Verify by* source-panel/onboarding tests and FS-12.A24's rendered pass.

**A14** (R37) — Fixture roots with distinct personal/bound model and instruction
sentinels prove actual supported setup or preflight refusal, never misleading success. Exercise
empty/nonempty/absent model and effort overrides, edited catalogue defaults, legacy snapshots,
resume/switch/rollback and native ancestor project layers. Credentialed adoption remains separate.

- **A15** (R38–R42) — Exercise Settings, optional onboarding and the existing API with
  disposable files and fake ACP as specified by FS-09.A66. Verify preview and Connect are separate
  operator actions, Skip causes no inventory, changed scope requires a new preview, and refresh
  gives a repair path even on first failure. Verify no obsolete report reappears after unlink,
  replacement or a later refresh. Verify inherited, overridden, skipped, unknown and stale states
  remain distinguishable in the applicable responses and on screen. Drive desktop New Agent from
  Connect through Apply and Reset. Check the submitted selection and ACP-confirmed IDs for the
  binding override, a deliberate catalog default and native inheritance, using distinct IDs.
  Verify matching, unset, ambiguous and unavailable native labels. Verify ordinary Resume after
  Apply or Reset and restart, explicit refresh after identical-source re-approval, and stale
  preview refusal after an unbound target is deleted and recreated with the same ID and type.

## 6. Deviations & open decisions

- **Federation effort is an explicit Chuck override.** R31 deliberately uses only the binding's
  stored override in launch precedence; a provider-native effective effort remains provenance and
  is not silently imported as a launch choice.
- **Detached import is planned, not shipped (R9).** Every discovered setup asset is currently
  `reference_only`; no verified provider-specific launch-injection path can honor an independent
  copy. Implementing detach requires a new specification update defining exactly which values/assets become
  Chuck-owned and how launches consume them.
- **Custom root/profile UI is incomplete.** The API accepts an explicit root and profile, but the
  current Settings/onboarding panel discovers only `root:"auto"` and has no profile picker.
- **Effective view.** Settings loads the Claude and Codex effective view through preview or
  refresh. The Antigravity binding view includes the current owner's allowlisted report and
  may retain that report with stale health while repair is needed.
- **Antigravity execution qualification.** Disposable source trees and fake ACP exercise the
  host implementation. The signed-in FS-09.A66 Launch and Resume receipts remain open.
- **Live provider verification is gated (A7).** Provider mappings are fixture-tested but must be
  reconciled against pinned real Claude/Codex versions before making compatibility guarantees.
- **Binary-versioned `agentdeck_docs` knowledge MCP is not shipped.** Legacy Phase 7.9 describes it,
  but it is separate from configuration federation and requires its own feature-spec update before
  implementation; current agents receive only the existing messaging MCP tools.

## 7. Traceability

- **Antigravity:** `internal/configsource/antigravity.go`,
  `internal/server/antigravity_config_sources.go`, and
  `internal/server/antigravity_config_start.go` own the reader, consent and startup admission.
  `TestAntigravityConfigBoundModelLifecycle` exercises the wire and retained conversation.

- **Persistence/schema:** `internal/config/sources.go`; migration v8 in `internal/state/schema.go`;
  frozen snapshot access in `internal/state/session.go`.
- **Resolution/security/freshness:** `internal/configsource/{claude,codex,manager,watch,security}.go`.
- **API/composition:** `internal/server/config_sources.go`, `launch.go`, `resume.go`, `switch.go`,
  `messaging_registration.go`.
- **UI:** `ui/src/schemas/configSources.ts`, `ui/src/api/configSources.ts`,
  `ui/src/features/settings/ConfigSourcePanel.tsx`,
  `ui/src/features/onboarding/steps/SourceStep.tsx`, `ui/src/api/sse.ts`.
- **Regression anchors:** `internal/configsource/*_test.go`, `internal/config/sources_test.go`,
  `internal/server/config_sources_test.go`, `ConfigSourcePanel.test.tsx`, `SourceStep.test.tsx`.
