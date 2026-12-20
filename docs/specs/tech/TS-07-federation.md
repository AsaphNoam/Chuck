# TS-07 — Configuration federation

**Status:** Partial
**Code:** `internal/configsource`, `internal/server/config_sources.go`, launch/resume/switch composition, `ui/src/features/settings/ConfigSourcePanel.tsx`
**Absorbed:** exact Phase 7.5–7.8 mapping in the [phase archive manifest](../../archive/phases/README.md)

## 1. Scope

This spec owns the architecture for read-only discovery and composition of Claude Code/Codex native
configuration: authority, provider resolvers, preview consent, binding persistence, effective views,
freshness/watch behavior, cache, launch freezing, and redaction. R20–R24 specify the
Antigravity extension. FS-08 owns user-visible behavior.

## 2. Design & constraints

**R1 — Federation is one-way.** Native provider files remain authoritative in linked and mirrored
modes. Chuck persists a binding, approved roots, and explicit overrides; provenance,
fingerprints, generation, and health are derived manager/snapshot/cache state. An optional
owner-only mirror is disposable cache. Chuck never writes the native source.

**R2 — Resolution is provider-native and pure.** Claude and Codex resolvers implement their real
precedence and inventory rules from an explicit source root/project/profile plus an approved-root
set. Resolution reads bounded allowlisted files, follows imports only inside approval, and returns a
redacted effective model plus a sanitized report; it performs no writes.

**R3 — Discovery does not grant consent.** Discovery returns candidate roots/metadata. Preview
resolves a selected candidate/mode/project and mints a short-lived single-purpose token binding the
source root, profile, mode, fingerprints, and redacted result. Bind consumes a matching unexpired
token; source-root/profile/mode changes require re-preview.

**R4 — Consent is backend/source-root scoped; resolution is project-aware.** A backend binding can
serve different Chuck projects. Every resolution admits the currently selected canonical
project root for that resolution, without persisting it as new source-root consent or requiring a
new preview merely because the Chuck project changed.

**R5 — Effective composition has explicit precedence.** Launch-explicit values beat Chuck
binding overrides; overrides beat provider-native resolved values; absent explicit/override values
are natively inherited by omitting the ACP model where required. Every effective field carries
provenance (`explicit`, `override`, native source, default/absent).

**R6 — A launch freezes what it used.** Before a new launch or resume-with-refresh, the manager
resolves fresh and rejects invalid/approval-conflict state. The redacted effective object and
fingerprints are stored in the session snapshot. Normal resume and runtime/backend switch carry the
frozen snapshot unless resume explicitly requests config refresh.

**R7 — Watchers are acceleration; launch freshness is correctness.** Bindings populate immutable
manager generations. Startup hydrates every persisted binding before watch/sweep starts. fsnotify
with debounce handles prompt edits; a periodic sweep covers missed events. Every launch still
performs a fresh resolve independent of watcher timing.

**R8 — Health transitions are explicit.** Resolution produces healthy, stale, source-invalid,
approval-required, or source-conflict states with sanitized changed-field metadata. On refresh
failure the last known redacted generation may remain visible as stale, but cannot silently pass a
fresh launch gate.

**R9 — Mirrored data is disposable cache.** A mirror contains only copyable/redacted effective
material, is owner-only, generation-addressed, and can be regenerated from native authority.
Reference-only/unsupported assets are inventory metadata, not copied content.

**R10 — API/UI never expose source contents or secret values.** Effective view exposes high-level
values, provenance, field/key names, asset kinds/paths/hashes, health, and changed keys. It does not
return native file bodies, environment values, credential material, hook bodies, or tokens after use.

**R11 `(planned)` — Detached import materializes only copyable contracts.** Detach will make a
Chuck-owned copy only for fields/assets with a verified injection path. Until then
`detach=true` returns `501 not_implemented`; ordinary unbind works.

**R12 `(planned)` — Provider compatibility is acceptance-gated.** Pinned real Claude/Codex versions
must prove discovery, precedence, native model inheritance, refresh, launch, and resume before the
release claims complete federation compatibility.

**R14 — The stored effort override becomes resolver input.** The binding's effort
override, already resolved and redacted into the effective view, is handed to TS-01.R12's single
`resolveEffort` as the tier below an explicit launch effort and above the model's `default_effort`
— the same position the model override already occupies. Federation gains no second resolution
order and no new persisted field: `config-sources.json` and the frozen launch object keep their
current shapes, and the value they already carry simply stops being inert. A bound launch whose
override names a level the selected model does not declare fails under FS-09.R42 like any other
undeclared level; the source is never rewritten to repair it (R4).

**R15 — Backend-catalog replacement reconciles source ownership.** After a successful complete
`backends.json` save, the server removes persisted bindings whose backend key is absent or whose
provider no longer matches the backend type, then drops their manager generations. A Settings-only
draft is not a backend identity and cannot enter the bind route; that rejection precedes preview
token consumption. Compatible bindings are retained.

**R16** — Ordinary source connection retains the existing preview-token/bind protocol,
composed server-side for TS-03.R23 and client-side for an already persisted backend: a standard
auto-root `linked` preview with no project followed immediately by its matching bind. An omitted
project resolves only the provider's user-level source during connection; the persisted binding
remains backend-global and later launches still pass their actual project to R2/R4's project-aware
resolver. The regular UI and item-create request never select a root, profile, project, claim set, or
binding mode. Preview-token expiry, one-use consumption, and fingerprint re-checking remain
unchanged; simplifying the interaction never weakens consent or path approval. `mirrored` remains
accepted by existing API callers and persisted bindings for compatibility, but the regular flow does
not offer it or present it as recovery for failed `linked` discovery/resolution/bind because it uses
the same resolver and only adds a post-success disposable cache.

**R17** — An enabled bind (`enable_model_sync:true`) is the sole source-connection seam
that turns on the target backend's `AutoSyncModels` flag and performs its immediate provider-specific
add-only import. It reuses the existing Codex/Claude local readers and merge rules rather than
parsing native model files in the handler: Codex includes declared reasoning metadata, Claude
imports only configured selectors, and either reader's missing/invalid input is a reported zero-model
success.

Before persistence, the handler validates backend/provider/token and computes a replacement source
manifest plus a normalized target-scoped catalog merge. Backend-catalog replacement, item creation,
source bind, and this merge share one catalog-mutation lock. Under it, enabled bind re-reads the
current catalog, confirms the target is still compatible and durable, changes only that backend's
autosync flag, and adds only previously unrepresented provider models. It never deletes or edits an
existing model, changes a default, calls whole-catalog startup sync, or writes another backend.

Enabled bind writes the merged catalog first and the source manifest second. If the source write
returns an error, it attempts to restore the catalog preimage, drops the attempted generation, and
returns an unbound connection failure. It installs a generation and publishes
`config_source_update` only after both writes return success. If the process stops between writes or
restoration itself fails, the explicitly accepted durable residue is only a compatible **unbound**
backend with autosync enabled and/or add-only imported models; source binding alone determines
connected status. The stable backend id plus target-scoped add-only merge makes retry idempotent and
convergent under INV §15: it cannot duplicate, delete, or overwrite catalog entries. For
TS-03.R23, the rollback preimage is taken after the new valid backend was created, so a returned bind
failure never deletes that backend. Ordinary callers omitting the flag retain the existing
source-only path.

**R18** — TS-03.R23's item-scoped create is the sole exception to R15's Settings-draft
boundary. The server validates and persists exactly one backend before initiating its optional
connection, without submitting, merging, or replacing the browser-local whole-catalog draft. The
item-create orchestration and full-catalog replacement share R17's mutation lock. `GET /api/backends`
returns a strong catalog `ETag`, and the Settings client sends that value in `If-Match` on a complete
replacement; after taking the lock, the server rejects a non-matching replacement with `409
backend_catalog_changed` rather than erasing an item committed since the draft was loaded. The
successful item-create response supplies the validator for the resulting catalog so its own merged
draft can still save. A source failure after creation returns the saved backend as unbound rather
than compensating away the successful create.

**R19 — Frozen selection and executable setup are separate from inventory provenance.**
TS-02.R53's explicit/native model choice is the single continuation authority; normalize empty
override resets before existing precedence, retaining effective provider model IDs separately from
catalogue keys. Pure resolution may inspect an approved root/profile, but execution support must
be preflighted before registration or switch teardown. The currently proven matrix is: Claude's
existing personal native config path and real project cwd; Codex's existing personal setup mirrored
into the owned private session home; documented model/effort overrides through native requests.
A distinct source root or nonempty selected profile without an independently verified setup-only
delivery route returns `source_invalid`, leaving the inspectable binding intact.

This refactor does not expand arbitrary-root execution support: do not point CLAUDE_CONFIG_DIR or
CODEX_HOME at the bound source, adopt its auth.json, stage an unapproved config tree, or invent an
ACP profile field. Personal authentication origin and Chuck-owned native session storage retain
TS-04.R20/R21/R71 ownership. Legacy ambiguous contracts require explicit refresh rather than
current-catalogue reconstruction, except TS-02.R53's unbound/explicit-switch catalogue-key rows. Any later broader root/profile capability is a separate verified
feature; a resolver preview alone is never evidence of native adoption.
*Implementation:* `composeFederation` normalizes empty overrides, then `preflightSourceSetup`
refuses a named profile or a root other than the resolver's discovered personal root with
`422 source_invalid`, before registration and, for refresh, before any process work. The frozen
choice lives in TS-02.R53's contract. Ordinary continuation of a frozen or legacy setup naming a
profile refuses the same way in `continuedContract`, before registration or switch teardown.
"Resume with latest setup" resolves and preflights against the resume's frozen working directory,
not the project's current cwd. Every bound Claude start (launch, resume, switch validation) also
checks the composed child environment through `preflightClaudeChildProfile`: an ambient, backend
or model `CLAUDE_CONFIG_DIR`, or `HOME` when that is unset, that selects a root other than the
discovered personal root refuses with `source_invalid` before registration. Unbound starts keep
their environment's own selection.

**R20 — Antigravity reads use per-operation confinement.** Persist only the canonical,
approved personal roots for the TS-04.R136 allowlist, never the whole home or a project root.
Resolve with those roots and, only for that operation, the canonical root of the authorized
project at the operation's cwd. An omitted project in preview or refresh supplies no project root.
Add directories, checkout ancestry, imported references and roots stored in reports or session
snapshots grant no authority. Apply project entries only with positive evidence of the selected
CLI's trust for that exact scope. Without it, skip the layer with a typed reason without opening
its entries. Detecting trust is read-only and must itself use a qualified, bounded source of
evidence. Unknown trust supplies no approval.

Use one reader for inventory, parsing, fingerprints and revalidation. Walk bounded names relative
to verified root handles with confinement and component identity checks at open. Reject redirected
roots, symlinks and entries replaced during the read. Use nonblocking, no-follow opens and admit
only regular files verified on the opened handle before reading. Reject multiply linked inputs
whose provenance cannot be confined. Read and fingerprint the same bounded bytes, then recheck
identity and stability before accepting the result. Never follow imports or discovery manifests.
An unsupported manifest, extra discovery scope or unverified ancestor can be reported as unproven.
It cannot justify native execution. Optional absent entries are recorded as absent. A missing
required file, malformed data, unapproved path or exhausted limit makes the resolution incomplete
and ineligible for launch with a typed repair reason.

Initial ceilings per resolution are 256 KiB per parsed file, 2 MiB total bytes read, 256 entries
visited across all roots, and three directory levels below each listed customization directory.
The same budgets include bytes used by fingerprinting and validation. Bound parsing depth to 32
and enforce budgets before allocations or recursive work. Give each resolve a two-second deadline
and at most four concurrent reader jobs process-wide, including previews, bind rechecks and
watchers. Coalesce background work and refuse overflow with a bounded retry reason. A cancel or
timeout retires the result even if a filesystem call returns later. An outstanding read continues
to occupy its slot until it exits. Limits return explicit incomplete status, with no truncated
generation admitted as complete.

**R21 — Antigravity preview and bind have separate claims.** The explicit preview
request names a saved target backend. Scope is shown before the read. Use the existing preview
route and its opaque, expiring one-use token. Token state commits the target backend/provider,
catalog item incarnation and binding revision (including absence), canonical personal roots,
mode, claims, profile selection, selected project
identity and canonical path (or absence), CLI trust decision and scope evidence, and a deterministic
digest over that selection and the relevant entries including absence, identities and fingerprints.
An explicit project is preview context only. The supported selection is the standard personal
setup and no named profile. The normal UI uses Linked and makes no automatic bind call.

Under R17's catalog mutation lock, capture the saved item's incarnation and binding revision
before preview reads and recheck both before issuing consent. Use a process-local incarnation
per live catalog item because tokens are process-local. Successful removal or provider retarget
retires the incarnation under the same lock as the catalog mutation, including when no binding
exists. Item creation and whole-catalog insertion give a recreated item a fresh incarnation even
when its ID, type and contents match. Same-item catalog edits keep the incarnation. A fully
rolled-back save keeps it. If restoration cannot be proved, retire consent for the affected item.
At Connect, check the saved backend ID, provider, incarnation and binding revision under that
lock before claiming the token and through manifest commit. Reject incompatible backends or
unsupported options without spending consent for a different valid target.
Re-read current project selection and trust evidence, re-resolve with R20, and compare the complete
preview selection and inventory at the manifest commit boundary. For project previews, order
token issuance and Connect's manifest commit with the project's lifecycle and mutation owners.
A changed selection, trust,
binding revision, root or file set invalidates the preview and requires a new one. One claimant can
atomically replace the owner-only source manifest with a new source approval identity and a new
binding revision, even for identical re-approval. Preserve the current model override when
re-approving a bound source. A first connection has no override. Consume the token on commit. Refusal or failed
manifest write leaves the previous catalog, binding and generations intact. An unchanged live
token may be retried after a write failure. Source bind accepts no model sync request or effort
override for Antigravity. A separate qualified import would require its own explicit action.
Catalog item creation does not perform this connection. Publish only after the manifest commit.
After an interrupted response, the read of the manifest-backed binding gives the committed result.

For TS-03.R22's separate override-only mutation, use the same lock and require the current saved
Antigravity binding and its exact revision. Validate a non-null model against qualified session
delivery for its provider ID. Apply or clear only the override, preserving the approved roots,
scope and source approval identity. This path performs no preview, token claim, inventory for
consent or source re-approval. A successful write installs a new binding revision and retires the
old refresh owner under R23 before publication. A rejected request or failed write leaves both
identities and the effective view intact. Persist the source approval identity and binding revision
in the owner-only manifest. Hydration on restart preserves both; only the revision is projected
for conditional writes and Launch.

**R22 — Antigravity admission covers the actual child.** Use one check for bound
Antigravity ACP starts, including Launch, Resume/wake, Switch targets and rollback, and other
start paths relying on the frozen setup. Its inputs are the selected executable identity/version
and operation-qualified route, final args, composed child environment and its effective personal
setup and auth origin, actual canonical cwd and startup discovery roots, CLI workspace trust,
binding ownership and read proof. Account for ambient/backend/model selectors, repository ancestry,
add-directory discovery and unsupported manifests in determining the child's setup footprint.
Require proof of equivalent inputs at the start boundary, including executable and source
substitution. A fresh resolve alone does not prove what the child opens. If the route cannot bind
approved inputs to the child through startup, or cannot keep untrusted or out-of-scope setup
unapplied, refuse `source_invalid` or `approval_required` before registration or Switch teardown.
Recheck proof at spawn and before publishing the confirmed start. Serialize these claims with
binding changes and fence candidate work and callbacks when proof is lost during startup. Bound
routes with no operation-specific receipt stay unavailable in production.
For Switch, recheck the target and rollback proof after any turn cancellation and hold
the authority through source Stop. Admit the confirmed contract, applied runtime identity,
running record and initial status as one transaction under the candidate's generation claim.
Reindex preserves the committed bound selection if a resume marker is missing.

For a fresh selection use the explicit provider ID, then the normalized binding override, then
native omission. For desktop New Agent carry the connected choice separately from any catalog
default used for display or ordinary catalog composition. At the shared composer, resolve a
deliberate catalog key to the provider ID. An omitted `model` supplies no explicit choice even
if catalog composition populated a default. Check a supplied `config_source_revision` under the
same admission claim as binding ownership, including if the binding is now absent. Distinguish
catalog keys, configured values and the effective ID confirmed under TS-04.R136.
Store the confirmed ID for both choice kinds in TS-02.R53's
execution contract, including the observed ID alongside a native choice. Store only redacted scoped
setup proof, its source approval identity, and current-choice provenance. The setup proof does
not include the mutable override or binding revision. For ordinary continuation revalidate current
authority and the frozen setup proof, then preserve the model choice kind and ID, regardless of changes to
catalog aliases or binding overrides. An override-only edit replaces the refresh owner under R23
while preserving the source approval identity. Unlink or re-approval creates a new authority
identity even for the same path. An explicit model selection on continuation changes only that
choice. If the original authority was removed or replaced, the effective setup changed, or a
legacy record lacks proof, require explicit refresh or repair. For `config_refresh:true`, resolve
the current binding and precedence at the frozen cwd with existing project authorization. If
unlinked, use the existing catalog path and clear bound provenance on success. Commit a replacement
contract only after successful start confirmation. Keep permissions, auth origin, conversation
identity and native session ownership under their existing contracts. Unbound starts do not enter
the Antigravity federation admission path.

**R23 — Antigravity refresh has a binding owner and an order.** Give each committed
binding incarnation a distinct identity, including replacements with identical contents. Serialize
ownership changes with manifest mutation. Fence every resolution (manual, watcher, sweep,
hydration or launch) with the binding identity, current scope identity, and ordered attempt for
that backend/scope. Recheck all three at effect time. Only the latest current attempt may install
success or failure, schedule watches, install a mirror or publish an update. A superseded launch
resolution may retry under current authority within its budget or return a typed conflict. It
cannot serve obsolete launch input. Successful unlink, prune or replacement invalidates pending
claims, watches and the old cache before returning. In-flight reads retire their results and can
start no further reads under revoked authority. Failed unlink leaves the prior owner intact.
Project scope changes retire their previous reports and watch claims. A start with different
working-directory or discovery inputs owns separate evidence and has no report or watch effects.
An owned timeout can install a typed stale status at its deadline. The late read adds no effects.
The first failed resolve installs stale health with no effective view. Later failures can retain
only the current owner's last-known-good display. On restart derive ownership from the manifest
and hydrate before watching. The panel ignores responses and invalidations older than its current
binding and request order, and clears pending preview/refresh state when the owner changes.

**R24 — Antigravity reports are allowlisted at the reader boundary.** Preview and
refresh share a bounded projection containing scope (personal/project), allowlisted field and
asset kinds, fixed relative path labels for known locations, status, provenance, and typed skipped
or unsupported reasons. Expose a model selector only after matching it to a recognized provider
model ID. Asset counts use the inventory bound and arbitrary filenames and selectors are omitted.
Separate native configured values, Chuck override, provider-confirmed effective and unknown.
Arbitrary native keys and unclassified values contribute only a fixed unsupported/passthrough reason. Cache and
session projections take only the allowlisted subset needed by their readers. Per-file fingerprints
stay private to host resolution. Retain a scope and digest for continuation checks in the internal
session contract. Use fixed diagnostic codes and bounded messages from the reader onward,
including parse, path, limit and child failures. Exclude source
bodies, auth stores or values, environment values, MCP headers and endpoint data, and hook bodies
from serialized output and diagnostic causes. SSE uses only its existing identity, generation,
health and changed-field envelope. Keep existing local and paired-phone guards and projections.
For bound ACP, record fixed, generation-correlated reasons for malformed frames, RPC refusals,
structured turn failures and abrupt exit. Drain stderr without retaining or projecting its text.

## 3. Interfaces & data shapes

`config-sources.json` version 1 stores one binding per backend: provider/root/profile/mode, claims,
approved roots, and explicit overrides. Fingerprints/effective data are held in manager generations,
health is derived by resolution, and frozen effective data belongs to the session snapshot; mirror
cache is regenerable. Preview tokens are in-memory, expiring, and single-use.

REST/SSE routes are listed by TS-03. The `config_source_update` event identifies backend, optional
project, generation, health, changed field names, and stale state; a backend-global connection event
does not require project. It never carries source content.

## 4. Invariants

- **INV §1:** startup/rebind/reconnect repopulates watcher generations and republishes derived state.
- **INV §3:** the session freezes the effective launch object and provenance it actually used.
- **INV §10:** native source is authority; mirror/effective views are cache/projection with explicit
  refresh boundaries.
- **INV §13:** every provider path/error/effective view crosses the redaction boundary.
- **INV §15:** the catalog-first best-effort boundary exposes only retry-safe add-only unbound
  residue; binding remains the connected-state authority and publication follows both durable writes.
- **R13 — TOCTOU closure.** Bind verifies the preview-bound fingerprint/selection immediately before
  committing; a changed source requires a new preview rather than accepting stale consent.

## 5. Deviations & open decisions

- Detach is not implemented (R11); the UI shows it as unavailable and unbind remains supported.
- Custom root/profile controls are not exposed in the normal UI although the API/resolvers support
  them. Effective-view SSE invalidation and prompt watch registration have known usability gaps.
- Real-provider acceptance in R12 is credential-gated. Fake/fixture coverage proves Chuck's
  resolver/manager behavior, not undocumented provider compatibility.
- **Accepted enabled-bind residue (R17).** The backend catalog and source manifest remain separate
  owner-only JSON authorities. A crash between their atomic writes or a failed compensation may
  leave autosync/add-only target models on an unbound backend. This is intentionally preferred over a
  false binding: connected status comes only from the manifest, no existing catalog value is
  overwritten, and the stable backend id makes retry converge safely.

## 6. Traceability

- Store/manager/watch: `internal/config/sources.go`, `internal/configsource/manager.go`, `watch.go`.
- Resolvers/redaction: `internal/configsource/claude.go`, `codex.go`, `types.go`, `security.go`.
- Server/composition: `internal/server/config_sources.go`, `launch.go`, `resume.go`, `switch.go`.
- Item create/enabled bind: `internal/server/backend_create.go` (`createBackend`,
  `connectNativeConfiguration`) and `config_sources.go` (`bindConfigSource`, `persistBinding`,
  `restoreCatalog`, `readBackendsForWrite`); the shared catalog lock is `Server.catalogMu`.
  `internal/server/backend_create_test.go` covers idempotent create, catalog/source failure and
  residue, target-only merge, lock serialization, retry convergence, project-free connection, and
  mirrored compatibility.
- UI: `ui/src/features/settings/ConfigSourcePanel.tsx`, onboarding `SourceStep.tsx`.
- Regression anchors: `TestHydrateBindingsPopulatesGenerations`, provider resolver precedence/
  symlink/redaction tests, `TestComposeLaunchFreezesFederationConfig`, UI mirrored-token and override
  tests.
