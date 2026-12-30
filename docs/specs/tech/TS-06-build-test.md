# TS-06 — Build, test & delivery

**Status:** Partial
**Code:** `Makefile`, `go.mod`, `ui`, `internal/server/ui`, `install.sh`, `scripts/`, `internal/cli/`, `.github/workflows`
**Absorbed:** build/test sections in the [phase archive manifest](../../archive/phases/README.md) and contributor guidance formerly duplicated in [`CLAUDE.md`](../../../CLAUDE.md)

## 1. Scope

This spec owns supported toolchains, build tags, UI embedding, release/install constraints, required
verification, spec linting, and test conventions.

## 2. Design & constraints

**R1 — retired 2026-07-15:** This described the source-build toolchain before the planned private
Node runtime in R13. Source-build requirements remain part of R13.

**R2 — Release builds enable FTS5.** Every distributed Go build uses the `sqlite_fts5` tag. The
untagged path remains supported solely as the tested metadata-search fallback; a release command
without the tag is a defect.

**R3 — The UI is embedded, not hand-edited.** `ui/src` is the source. `make embed` builds the Vite
app and copies `ui/dist` into `internal/server/ui/dist`; agents never edit the embedded output.

**R4 — Standard targets have stable meaning.** `make build` creates the tagged binary; `make test`
runs spec lint plus both Go variants; `make dist` builds UI, refreshes embed output, and builds the
tagged binary; `make check-specs` runs the mechanical spec contract.

**R5 — Local checks follow the affected behavior.** Go product-code, Go dependency or Go build-behavior
changes run both Go test variants and the tagged build; concurrency hot spots add focused race tests.
UI-only source changes run UI tests/build and spec lint, adding focused Go integration checks when a
Go-facing contract changes. Refreshing generated UI embed output alone does not require Go suites.
Documentation, workflow and verification-tooling changes run spec/link checks and the focused checks
needed to validate the changed claims or tooling, without inheriting unrelated product suites.
Run focused checks while iterating and the applicable completion checks once after final relevant edits.
Passing checks may be reused across work, fix and release when their relevant source, dependencies,
command/flags and environment are unchanged and the prior command, result and checked revision/scope
are recorded. CI retains R8's full clean-clone checks; release requires full Go/UI evidence under
the `/release` skill, allowing this reuse. Failures remain visible and may not be hidden by removing or
weakening tests.

Local UI verification commands share one exclusive, checkout-local lock. `make ui`,
`make embed`, and the source installer hold it across dependency replacement and build,
including the embed copy where applicable. Use `cd ui && npm run deps:ci` for a standalone
clean install. It shares the lock with `npm test`, `npm run build`, and `npm run check:styles`.
A concurrent command exits with retry guidance before touching dependencies or build output.
The lock uses macOS `lockf` or Linux `flock` and is released when its owning processes exit.
Run raw npm dependency mutations and ad hoc Vite commands separately from verification.
Vitest defaults to one fork per run to fit the measured local verification budget.

**R6 — Acceptance tests name the requirement they prove.** New or materially touched tests that prove
a feature acceptance item include an exact `FS-nn.Ak` comment. Specs point back to load-bearing
tests/code; behavior/architecture commits carry relevant IDs in the subject or `Spec:` trailer.

**R7 — Spec lint enforces mechanics, review enforces truth.** Automated checks validate filenames,
headers/status, local R/A uniqueness, index parity, planned/current consistency, relative links,
citations, conflict markers, and tool-wrapper artifacts. They do not infer semantic completeness.

**R8 — CI repeats shared checks from a clean clone.** Pushes to `main` and pull requests run spec
lint, both Go variants, `go vet`, UI install/tests/build. CI uses read-only repository permissions
and cancels superseded runs; it does not rewrite embedded tracked output.

**R9 — Tests isolate user state and external providers.** Tests use temporary
`CHUCK_HOME`, deterministic fake ACP peers, in-process HTTP handlers, and fixtures. Credentialed
real-CLI acceptance is an explicit manual gate and never silently substitutes for automated tests.

**R10 — retired 2026-07-15:** This single-binary delivery assumption is superseded for the planned
macOS release by R13–R21. Source-built Chuck remains a single Go binary.

**R12 — Source installs pin the official Claude adapter.** When `INSTALL_ACP=1`,
`install.sh` installs the exact reviewed `@agentclientprotocol/claude-agent-acp` version and checks
for its Node 22 runtime floor. Ordinary source builds require Node 20.19 or newer for the UI
toolchain and do not mutate global adapter installations unless explicitly requested.

**R13** — The release build has two supported delivery forms with separate contracts:
source builds follow `go.mod` and the Node 20.19-or-newer UI/CI baseline, while the GitHub Releases
MVP targets only `darwin/arm64` and ships a private Node 22-or-newer runtime. Every release binary is
built with `sqlite_fts5`; an untagged binary is never packaged as a release runtime.

**R14** — Release assembly is deterministic from a versioned packaging manifest and
lockfile that pin the Node distribution, `@agentclientprotocol/claude-agent-acp`,
`@agentclientprotocol/codex-acp`, `@openai/codex`, and their runtime dependency closure. The release
job verifies those pinned inputs before it creates an archive; an installer never runs npm, resolves a
package range, builds the UI, or compiles Go on a recipient's Mac. A version-locked patch may amend
one pinned adapter only when its filename identifies that exact package version, clean-install
application is fail-closed, the required output is checked before packaging, and the manifest's
component version carries a Chuck patch suffix rather than presenting upstream bytes.

**R15** — A release archive contains only this versioned layout:

```text
chuck-<version>-darwin-arm64/
  bin/chuck                     # wrapper
  libexec/chuck                 # FTS5 Go binary
  runtime/node/bin/node
  runtime/node_modules/@agentclientprotocol/{claude-agent-acp,codex-acp}/dist/index.js
  runtime/node_modules/@anthropic-ai/claude-agent-sdk-darwin-arm64/claude     # bundled Claude
  runtime/node_modules/@openai/codex-darwin-arm64/vendor/aarch64-apple-darwin/bin/codex
  runtime/                      # pinned adapter dependency closure
  manifest.json                 # version, target, component versions and archive identity
```

The wrapper exports `CHUCK_RUNTIME_ROOT=<version>/runtime` and executes `libexec/chuck`.
It changes neither PATH nor any provider executable override (R30). Managed adapters launch as the
private `node` running their entrypoint by absolute path, never a globally installed Node or ACP
adapter. Source builds have no managed root and keep their existing PATH behavior.

**R16** — The installer places immutable version directories below
`~/Library/Application Support/Chuck/versions/`, keeps the selected version through a `current`
pointer, and exposes one stable user command shim. That application root is distinct from
`CHUCK_HOME`; release assembly, install, update, rollback, and uninstall must never write user
configuration, state, transcripts, or credentials there.

**R17** — A GitHub Release publishes the archive, a SHA-256 checksum, and a small
machine-readable manifest naming the exact version, `darwin-arm64` target, archive filename, size,
and checksum. The installer and updater download to a same-filesystem staging directory, verify the
checksum and internal manifest/layout before activation, then atomically install the version and
switch `current`. No partial directory is reachable through the stable command.

**R18** — Release activation retains the immediately preceding verified version as
`previous`. `chuck update --rollback` atomically restores that version. A failed update, failed
rollback, or an installer interrupted before activation leaves the old `current` pointer intact;
activation never signals or replaces a running dashboard process.

**R19** — `chuck update` is the only update mechanism. It obtains release metadata
only when explicitly invoked, supports check-only/non-interactive confirmation behavior from
FS-10.R7, and performs no background check, download, telemetry, or update. Concurrent installer or
update invocations serialize around one install root; a contender exits without changing it.

**R20** — Guided authentication is implemented as a CLI delegation boundary, not an
installer credential protocol. `chuck auth claude|codex` resolves the selected private adapter
and its compatible provider login path, attaches it to the caller's terminal, and returns a bounded
success/cancel/failure result. It accepts no credential value flags, writes no credential material to
the application runtime, and does not log child stdout/stderr except sanitized actionable failure
detail. Interactive install may invoke this command; non-interactive install never does.

**R21** — Release CI verifies archive contents, FTS5 tagging, pinned component versions,
private-wrapper resolution, checksum rejection, fresh-home installation, explicit update/rollback,
no-start/non-interactive behavior, and preservation of a pre-existing `CHUCK_HOME`. It runs the
automated portion on a macOS arm64 runner or equivalent arm64 macOS environment. Credentialed Claude
and Codex login/chat checks remain manual gates and cannot be represented as release CI success.

**R22** — The release runtime declares and lockfiles the exact direct `@openai/codex`
dependency whose platform binary is the bundled Codex, and validates both bundled native providers
(running each `--version` without Node) alongside both ACP adapters before packaging. The manifest
records the bundled `claude` and `codex` versions. The lockfile and assembled runtime resolve exactly
one `@openai/codex` package at that direct version; assembly rejects a nested second copy. Since
2026-10-04 the wrapper no longer exports a default `CODEX_PATH` or `AGENTDECK_CODEX_VERSION`: the
bundle is used only when a backend explicitly selects it (R30, TS-04.R75). Source and release
command-tree tests prove `chuck auth claude|codex` is present; release tests prove an explicit
Bundle choice resolves both providers under the published root without a global install. Existing
installed release directories remain immutable: a command absent from an older version requires an
explicit reinstall/update to a newer release.

**R23 (planned) — The action client is the exact running Chuck binary.** Source and release
launches resolve `os.Executable()` to an absolute path and inject that immutable/current-version
path for chat actions; they do not depend on `PATH`, a global install, or a second artifact. Source,
archive, installed-version, retained-rollback, and update tests invoke representative action help and
transport behavior through that path. Release remains blocked until pinned credentialed Claude,
Codex, and OpenCode sessions pass FS-17.A9; fake providers cannot satisfy that gate.
Implementation is also blocked until the exact packaged Codex and ACP adapter prove FS-17.R20 under
the default sandbox. Enabling broad network access or substituting a filesystem transport does not
pass this build gate.

**R24 — The rename is one cut through build, release, and distribution identity.** The Go
module follows the renamed Chuck repository under the existing GitHub owner, with every internal
import path and version `-ldflags -X` target tracking it; the command directory becomes `cmd/chuck`;
the built binary, the wrapper shim at `bin/chuck`, the FTS5 binary at `libexec/chuck`, the
manifest's required layout and its component key, the archive name
`chuck-<version>-<target>.tar.gz`, the staging and versioned release directory names, the
assembled runtime's package name, the install tree default
`~/Library/Application Support/Chuck`, the installer's `CHUCK_*` variables, and the release
workflow's smoke test all rename together. There is no transitional release that publishes both
names and no compatibility alias, because FS-10.R25 moved the sole existing install through a fresh
installer run rather than through an in-place update, so no already-installed client has to parse a
manifest or resolve an archive under the new name. The release repository constant moves to the
renamed GitHub repository; renaming that repository is an operational step, and this specification
deliberately does not rely on GitHub redirecting REST API calls or release-asset downloads, because
GitHub documents redirects only for web links and git clone/fetch/push. Verification is a
repository-wide assertion that no build, release, or packaging artifact still spells the old name,
run in CI alongside the existing archive-content checks (INV §10).

**R26 `(planned)` — The Codex ACP capability bump is reproducible and provider-verified.** Release
inputs pin `@agentclientprotocol/codex-acp` exactly at `1.12.0` and direct `@openai/codex` exactly at
`0.154.0`; lockfile, assembly constants, manifest expectations, wrapper/archive fixtures and release
documentation move together. Assembly still proves one installed Codex package, hashes the reviewed
unpatched adapter bundle, applies the version-named no-consumption steering patch with zero fuzz,
hashes the complete patched output, and reports the component as `1.12.0+chuck.1`. A source
comparison test proves the patch is still semantically required instead of assuming its old offset.
R32 moved these pins to `2.1.1`/`0.159.3` on 2026-10-06; its owed receipt now runs against them.

Automated contract fixtures exercise canonical and absent capability advertisements; root/nested
reasoning; native child lifecycle and legacy fallback; background task reconstruction, targeted stop
and provider restart; fork success, pagination, cyclic/oversized cursor refusal and compensating
delete; canonical tool names; matching/stale/truncated file reports; and MCP elicitation completion.
The fake derives closed request/update shapes from the reviewed 1.12.0 protocol, not Chuck's
mapper. Before release, one credentialed Codex receipt covers chat, model/effort/fast application,
MCP, steer idle fallback, thought delivery, one native subagent, one background command and targeted
stop, clone/fork with multi-page history, canonical tool name, file report, stop/resume and load. It
records the exact adapter/CLI versions and cannot be replaced by fake-ACP success (INV §12/§17).

**R27 — Remote control pins its Tailscale dependency and toolchain.** `tailscale.com` is
required at one exact version, and `go.mod`'s `go` directive rises to that module's minimum (≥ 1.26.6
as of v1.102.5); CI, release, and documented source toolchains move together (CI and release read
`go-version-file: go.mod`; an older local toolchain switches through `GOTOOLCHAIN=auto`). The
release binary's growth is accepted: the stripped `sqlite_fts5` build measured 15.9 MB before and
39.8 MB after (+22.8 MiB, 2026-09-28, with `webpush-go` v1.4.0 and `rsc.io/qr` v0.2.0 also
pinned). A bump re-verifies the TS-13 evidence surface —
`ListenTLS` prerequisites, `WhoIs` fields, `StatusWithoutPeers` auth URL, and `Close` behavior —
before landing. Automated tests exercise the remote chain through a fake listener and fake `WhoIs`
and never contact a real tailnet or push service; FS-20's manual gates own those.

**R28 — retired 2026-10-03:** Dependency-only bundle policy replaced by explicit choice in R30.
**R29 — retired 2026-10-03:** Broad compatibility gate replaced by finite verification in R31.

**R30 — One current managed bundle per provider, one shared integration stack.**
Preserve the immutable Node/ACP/SDK closure, verified manifest and Codex steering patch. Expose the
release's existing Claude native dependency and directly pinned Codex as the single supported
Bundle choice for each provider; identify deterministic entrypoints/versions in the verified layout.
Reuse them rather than adding downloads, duplicate fallback packages, alternate adapter versions,
or a bundle registry. Old release directories stay immutable for application rollback only.

Replace R15/R22's implicit selection: the wrapper publishes its managed root but never overwrites
user executable overrides, exports a packaged version as catalog authority or shadows user PATH
with private provider bins. Launch adapters through absolute private Node/entrypoint paths. For an
explicit Bundle selection, resolve the existing platform package's native provider executable
(including Codex's vendor binary), including auth/Claude terminal, without requiring global Node; Installed npm CLIs
retain their user environment/Node. Reuse the existing launch abstractions rather than a second
driver. Both modes use the same managed adapter and patch set. Source builds use their documented
adapter installation and report Bundle unavailable without a managed release root.

Keep deterministic release checks, replacing assumptions of automatic private-provider execution
with explicit-mode marker tests. R20's auth ownership follows FS-10.R21/TS-04.R71; R21 includes
missing Installed and explicit Bundle setup; R26's patch/capability gates remain. Update README,
installer guidance and operator knowledge for mode/update ownership and non-guaranteed session
downgrades. No independent runtime updater, background compatibility service or package stripping.

**R31 `(planned)` — Compatibility work has a finite scope, not a growing release matrix.**
For this change, at most four real-provider combinations: Claude and Codex, each using the current
bundle and one current stable Installed CLI, with its adapter/SDK/Node fixed. Record versions,
platform, auth mode and outcomes; reuse identical existing receipts. If versions coincide, do not
download a historical version just to manufacture a difference; marker tests still prove selection.
The smoke journey covers fresh chat, native resume, explicit model/effort application, one tool
approval/denial and cancellation, plus Steer where effectively supported. Exercise an existing
role/skill and MCP action in that same journey, not separate feature suites. Other existing feature
contracts retain their focused tests and independently owed gates; this change adds no real-version
matrix for fast/clone/native children/background work/file reports beyond their integration audit
and relevant regression fixtures under TS-04.R77.

Automated tests cover the shared resolver's two modes, override preservation, bundle absence,
auth/profile parity, update transitions and marker coverage of all process-start callers. Keep
read-only GET, bounded probe, refresh/save race, metadata-free persistence and cache-inequality
fixtures. Reuse shared capability tests for supported/unsupported/unknown and failure-preserves-
input; include Steer's misleading-adapter-advertisement regression. No per-version UI branches or
duplicated full lifecycle suites for each mode. Browser acceptance is two combined journeys in one
supported skin: (1) Installed update/refresh/model selection, (2) missing/incompatible Installed →
Settings Bundle save → explicit retry → return to Installed with overrides intact. Shared component
tests and the normal build closure cover other skins; do not multiply these journeys by provider
versions, skins, models or account types.

Run normal R5 closure once after the final relevant edit. Real-provider work requires normal
authorization/credentials and must not rewrite the user's global CLI. Owed receipts remain owed,
not passes. Later adapter/provider dependency bumps rerun only the affected provider's two-point
smoke plus existing patch tests; unrelated releases do not repeat it. A reproduced regression adds
one focused fixture, not all intervening versions. There is no recurring certification duty for
user CLI releases, historical support matrix, speculative minimum/maximum allowlist or emulation
layer. If the audit reveals a genuine incompatibility needing a larger framework, stop and report
that specific blocker for a scope decision; do not expand this unit or silently waive correctness.

**R32 `(planned)` — The 2026-10 bundle refresh is reproducible and provider-verified.** (Pins and
patch sequence superseded 2026-12-09 by R37; integrity obligations and outstanding receipts remain.) Release
inputs pin `@agentclientprotocol/claude-agent-acp` exactly at `0.85.1`,
`@agentclientprotocol/codex-acp` exactly at `2.1.1` and direct `@openai/codex` exactly at `0.159.3`
(TS-04.R79); `go.mod` pins `github.com/modelcontextprotocol/go-sdk` at `v1.8.0` (TS-04.R83).
Lockfile, assembly constants, `install.sh`, manifest expectations, wrapper/archive fixtures and
release documentation move together. R26's assembly proofs carry forward against 2.1.1: one
installed Codex package whose version satisfies the adapter's declared range, a hashed unpatched
adapter bundle, the version-named steering patch applied with zero fuzz, a hashed patched output,
the `2.1.1+chuck.3` component report and the source comparison proving the patch is still needed.
Claude's R86 background-quota repair likewise uses a version-named zero-fuzz patch against
the complete hashed `dist/acp-agent.js` and verifies the complete patched output before the
subsequent patches run. Run `scripts/release/test-claude-quota-patch.mjs` against the staged runtime
before packaging; its focused adapter-branch regression complements the isolated native replay
and does not replace credentialed provider acceptance.
TS-04.R109's quota-read patches apply next, one per adapter, each against the previous patch's
pinned output, with the same zero-fuzz and complete-output checks. Their contract tests,
`test-claude-quota-read-patch.mjs` and `test-codex-quota-read-patch.mjs`, run against that patched
output. TS-04.R113's complete-turn fork patches apply last, each with the same checks and its
contract test (`test-claude-complete-turn-patch.mjs`, `test-codex-complete-turn-patch.mjs`); the
quota-read tests run before them because they pin that patch's exact `_meta`. Claude's TS-04.R114
absorbed-prompt patch applies after its complete-turn patch, with the same checks, and runs
`test-claude-absorbed-prompt-patch.mjs` before the earlier Claude contract tests rerun. Claude then
reports `+chuck.4` and Codex `+chuck.3`, and `internal/backend.CodexACPPatchedSHA256`
tracks the final Codex output.
The fake ACP runtime adds the reviewed 2.1.1 AIR tool-call shapes, Claude notices and the Claude
steer-backgrounds-tool marker from the inspected dists, not Chuck's mapper. Real-provider evidence
reruns R31's two-point smoke for both providers, adding one notice (where a provider emits one),
one steer during a running command and one refused model switch where the account's policy allows
staging it; missing receipts stay owed.

**R33** (planned) — Think Tank closure follows R5 once after the final relevant edit, with TS-14.R18/
§4's focused state, runtime, MCP, REST/SSE, race and UI matrix. Independent provider-frame, wire
fixture and durable-row assertions prove ownership, publication, read checkpoints, privacy and
failure behavior. Render the specified desktop journeys in every appearance. A bounded
credentialed Claude and Codex smoke covers room-tool read/submit, an ordinary approval/denial,
private Send/Steer, native resume and end-only judge; record versions/results and keep missing
receipts explicitly owed. Fake ACP and documentation checks cannot satisfy those gates. Design
closure runs only spec lint, applicable twin-skill comparisons and diff checks.

**R34 — CLI parity closes through independent wire and process evidence.** FS-22.A1–A9
use temporary Chuck homes and loopback-only real server/fake-provider fixtures. When a journey
exercises the real Codex profile refresh, supply a temporary personal profile source and retain
server startup and shutdown diagnostics on failure. Compare the Cobra
surface against an independently reviewed FS-22.R8 operation list and registered server routes,
including explicit exclusions; do not derive expected coverage from the command table under test.
Assert actual method/path/query/headers/body, stdin bytes, output streams, exit status and durable
side effects. Exercise initial follow/reconnect/overflow/sequence races and process interruption,
stale consent/revision/ETag/permission targets, mixed bulk outcomes, multipart retry and binary-file
failure cleanup. Inspect built-binary help and run a bounded terminal/script journey through
agent conversation and management, pipeline/task/room control and redacted administration.
Update README/operator CLI examples and any shipped operating reference that actually describes
changed CLI behavior, retaining the scoped agent-action/MCP boundary. Follow R5's applicable
closure matrix once after final relevant edits; no UI/embed rebuild or rendered browser journey
is needed for an exclusively CLI change. Attachment evidence depends on FS-03.A62–A65's shipped
seams and remains distinct from live-provider support receipts. Existing manual tailnet/provider
gates are neither repeated by default nor satisfied by fake-provider CLI proof. Design-only
closure uses spec lint, skill twin comparison and diff checks.

**R35 — Tests earn their cost by protecting a meaningful contract.** Before adding or materially
changing a test, identify the behavior, independent expected-answer authority (INV §17), production
boundary and plausible defect it distinguishes. Check existing evidence first; extend or reuse it
when it already proves the same promise. Choose the smallest reliable test that observes the
relevant boundary, not necessarily the smallest helper. Add another level or case only for a
distinct unproved behavior or credible failure. No test-per-function, coverage quota, exhaustive
Cartesian matrix, duplicate happy-path layers, or assertions on irrelevant internal structure.
Do not remove useful coverage merely to reduce count; improve targeted redundancy within scope.

| Claim | Appropriate evidence and limit |
|---|---|
| Local decision/parser/transform/bound | Deterministic unit cases derived from the contract, with only relevant boundaries/negatives. |
| Durable transition or recovery | Actual store/transcript/transition-owner integration; assert retained state and recoverability. |
| Wire/command delivery | Actual serialization/argv/consumer decoding with independently grounded fixtures; permissive emission-only fakes do not prove consumption. |
| Race/retry/partial failure | Control the relevant schedule/failure; assert ownership, outcome and contract-relevant side-effect counts. `-race` alone does not supply the schedule. |
| OS/driver/provider behavior | Isolated real OS/driver evidence for platform claims; bounded live-provider receipts for provider claims. Neither substitutes for the other. |

Prefer stable outcome/state assertions; interaction counts matter when duplication or a forbidden
side effect is the contract. Reuse canonical helpers and failure-faithful doubles; do not create
large test frameworks or product abstractions only to test a small change. Use controlled time and
synchronization where suitable, retaining bounded real-time tests for actual timing/OS contracts.
Existing R5/R9 and INV §17 govern closure, isolation, live-gate limits and practical pre-fix proof.

**R36 — Every release has one completed architectural review and bounded finding closure.**
After release preparation, a fresh reviewer evaluates the combined candidate against Chuck's core
value as a reliable development hub (FS-00.R3/R13–R15), including unchanged affected consumers.
The `/architectural-review` skill owns the risk-based review and receipt. A completed review may have findings;
Must-fix findings block release until fixed. Fixes to those findings do not require another
architectural review for that release: the fix workflow records exact repair commits, focused
verification and closure in the existing receipt. Unrelated substantive changes require explicit
affected-coverage evidence, not a blanket exemption for all later changes.

`scripts/check-architectural-review.mjs` validates the committed candidate's previous-release
receipt, reviewed ancestry, closure evidence and post-review commit coverage before tagging and
in release CI before publication. It admits narrow administrative-only commits and exact verified
finding-fix commits without restarting review. It also rejects live Must-fix findings. The check
validates declared provenance/closure, not the reasoning or correctness of a review. Missing,
incomplete or uncovered evidence cannot be relabeled as an owed architectural review.

**One-release exception — v0.18.0 (2026-10-20):** the operator explicitly authorized release and
push with open fix items and waived the architectural review for this version. The release job
skips only this gate for v0.18.0; no review or finding closure is claimed. Open findings and manual
acceptance gates remain live. R36 and its mechanical gate apply to subsequent releases unchanged.

**One-release exception — v0.24.0 (2026-11-16):** the operator explicitly authorized release and
push with EXEC-6c open and the combined architectural review incomplete. The release job skips
only the architectural gate for this version. EXEC-6c and the review remain outstanding; all
other release checks and manual acceptance gates retain their usual requirements.

**One-finding exception — v0.28.0 (2026-12-03):** the operator explicitly authorized release and
push with ARCH-POST027-1 open. Antigravity ships with its currently verified behavior, and an
unproved MCP origin stays on ordinary approval. The real gate still runs locally and in release CI.
Only for release tag v0.28.0 with previous release v0.27.0 does it ignore that single unclosed
Must-fix, in the receipt and in its single-finding handoff entry. Every other finding, receipt,
ancestry, evidence and post-review commit check applies. ARCH-POST027-1 stays open; nothing is
recorded as fixed or verified. Later releases use the normal gate. On 2026-12-09 the operator
closed ARCH-POST027-1 by accepting the ordinary-approval scope in TS-04.R117; it was not fixed.

**One-finding exception — v0.30.0 (2026-12-22):** the operator authorized release and push
with the physical Android keyboard check for SKILL-PICK-IME-1 still owed. The normal gate runs
locally and in release CI. For release tag v0.30.0 after v0.29.0 it excepts that single finding
in the receipt and its single-finding handoff entry. The check remains outstanding. A complete
prepared-candidate review and all other release checks are required.

**One-finding exception — v0.31.0 (2026-12-24):** the operator waived the same physical Android
check for this version. For release tag v0.31.0 after v0.30.0 the gate excepts only
SKILL-PICK-IME-1, on the v0.30.0 terms above. The check remains outstanding, and later releases
use the normal gate.

**One-finding exception — v0.32.0 (2026-12-26):** the operator resolved the same physical Android
check for this version by waiver. For release tag v0.32.0 after v0.31.0 the gate excepts only
SKILL-PICK-IME-1, on the v0.30.0 terms above. The check has not been run, and later releases use
the normal gate.

**One-finding exception — v0.33.0 (2026-12-30).** The operator renewed the physical Android waiver
for this version only. For release tag v0.33.0 after v0.32.0 the gate excepts only SKILL-PICK-IME-1,
on the v0.30.0 terms above. The finding stays open and physical Android evidence remains owed.

**One-finding exception — v0.34.0 (2026-12-30).** The operator renewed the physical Android waiver
for this version only. For release tag v0.34.0 after v0.33.0 the gate excepts only SKILL-PICK-IME-1,
on the v0.30.0 terms above. The finding stays open and physical Android evidence remains owed.

**R37 (implemented 2026-12-09; R31-capped credentialed runs owed) — The December ACP refresh has reproducible inputs and bounded parity gates.**
For FS-09.R89–R91/A57–A59 and TS-04.R119–R122, pin Claude ACP `0.115.1`, Codex ACP `2.13.0`
and direct Codex `0.172.0`. Resolve one compatible Codex installation, not a second transitive
provider. Claude's target depends on Agent SDK `0.3.337` and ACP SDK `2.12.1`; Codex accepts
ACP SDK `~2.12.0`. The checked lock must resolve those exact SDK versions (deduplicated ACP
`2.12.1`). Retain private Node `22.22.0` and its existing archive integrity unless a demonstrated
dependency incompatibility requires a separately documented pin change. Keep wire protocol v1.
This supersedes R32's adapter/provider pins and exact patch sequence when shipped, not its
integrity obligations or outstanding receipts; the MCP Go SDK is outside this bump.

Update the package/lock, assembly, retained version-named patches, exact input/intermediate/final
SHA-256s, manifest/component versions, layout and installer/wrapper/archive fixtures, runtime
artifact constants, source-setup and release documentation together. Claude now distributes
multiple modules: its v1 implementation is `dist/v1/acp-agent.js`, while fork helpers remain
separate. Integrity and tests cover every modified file, not only the entrypoint. Retained
patches apply with zero fuzz. Remove obsolete patch application
and associated patch-only assertions only when R122's unpatched-upstream regression passes;
keep the behavioral regression. Assembly runs each retained contract against the staged final
runtime and verifies the reported component version matches its actual patch set. No hash or
receipt is invented at design time.

The newer Claude adapter sends session settings/MCP over stdin and documents Claude Code
`2.1.328` as the minimum for an explicitly selected executable. Reuse source-aware readiness and
runtime refusal under TS-04.R72/R76/R77, reporting this evidenced requirement for that adapter;
unknown version alone remains unknown and an explicitly old provider is not treated as a login
failure. Test essential rejection before prompt dispatch, source repair and explicit retry.
Audit the exact Codex app-server assumptions against bundled `0.172.0` and the chosen current
installed CLI rather than declaring the npm dependency range a global installed-version gate.

Keep R31's cap: both providers, each Bundle and one current Installed CLI, with versions,
platform, auth mode and exact patch artifacts recorded; coinciding versions need no historical
download. Combine persona/workspace, launch/resume, required settings, permission, question,
scoped coordination and Steer checks in those bounded journeys. A57–A59's full failure/race and
Edit/Fork matrix uses focused real-adapter/native-fixture contracts plus existing automated
regressions; it does not multiply live-provider combinations. Include one credentialed retained-
context Edit/Fork check per provider and one bounded quota read per provider, reusing any
matching gate receipt. Clearly retain every unavailable live/device check in ACCEPTANCE-GATES.
Refresh the fake peer from independent target captures, including legacy subagents, questions,
notices, config rebuilds, failures and background work; do not author both sides from the mapper.
Run ordinary Go/build closure and relevant focused race/assembly checks once at implementation
closure. No product UI change or screenshot matrix is introduced by this compatibility refresh.

**R38 (planned) — Keep the optional Antigravity component immutable across release transitions.**
Extend R15 for one optional Antigravity executable at a fixed path inside the version's runtime.
Before real assembly require redistribution authorization for the exact `darwin-arm64` artifact,
an official version and build pin, the source artifact digest and recorded provenance. Record the
Chuck release version, target, component version and build, relative executable path, size and
SHA-256 of its bytes in the internal manifest. Verify agreement with the approved pin at assembly
and with the verified archive at staging. Keep legacy and installed-only layouts valid when both
the component declaration and payload are absent.

Use one component verifier for package assembly, staging, activation, reuse, rollback and
Bundled process admission. Verify that the fixed path and directory chain are inside the physical
version root, the payload is a regular executable of the declared architecture, and its size and
digest match. Reject symlink or hard-link aliases and missing, undeclared, mismatched or altered
payloads. Under the existing install lock, durably retain the archive-verified identity per
version in release-owned admission metadata before pointer publication. Bind installed checks to
that identity, including when checking a retained version without its original archive. Reuse a
same-version directory only after its identity and bytes match the incoming verified archive.
A mismatch refuses reuse without overwriting the directory. An interrupted stage may resume or
discard its own unpublished work. It cannot replace a published directory or confer availability.

Before Bundle can be offered or exec admitted, enforce a macOS write boundary that covers the
Bundled process tree and any updater helpers. Protect release executables, manifests, admission
metadata and the directory entries and pointers that can replace them. The protection must deny
in-place writes, unlink, rename and replacement for both running and retained releases. Set it
before handing off to the provider and preserve it across supported terminal drivers. Verify that
the checking-to-exec handoff selects the same protected file, including when the managed path is
replaced during preflight. Ordinary file mode bits under a shared owner are insufficient. If
protection or the TS-04.R137 updater receipt cannot be established, leave Bundled unavailable for
that artifact or route. The boundary governs Chuck-managed invocations. Identity verification
detects out-of-band changes before reuse, activation, rollback or a subsequent Bundled start.

Validate the destination under the install lock before changing either pointer. R39 owns pointer
publication and recovery, including when the active runtime predates this requirement. A corrupt
rollback target refuses before pointer publication. A verified legacy rollback target is allowed
with the FS-09.R101 disclosure. Running dashboards stay rooted in their own physical release.
Repair can select another verified Chuck release or explicitly save Installed. It cannot rewrite
a retained release in place or invoke a native updater.

Fixture qualification uses Chuck-owned dummy artifacts and disposable roots only. Exercise both
Installed and Bundled, including an updater-capable marker that attempts writes and directory
replacement, and verify identities after competing and interrupted operations. Production assembly,
Bundled enablement and signed-in route qualification have the separate gates in this requirement
and TS-04.R137. Production receipts cannot be derived from fixtures. Signing and publication
remain release operations.

**R39 (planned) — Keep the release writer available across application rollback.** For
FS-10.R28–R29, supersede R16–R19's version-local mutation path at the supporting installer
cutover. Keep the published archive checksum and its bootstrap entrypoint `libexec/chuck`.
Supporting archives use a distinct required internal manifest (`runtime-manifest.json`) and
omit the legacy internal `manifest.json`. The `v0.29.0` `StageArchive` runs `VerifyLayout`
on the extraction **before** checking for a reusable version directory, so it rejects this
layout even with the intended version already present. The documented installer checks the
published checksum and invokes the incoming Chuck binary's `release install`. That binary
re-verifies the archive and owns the first activation while holding the existing install lock.
Supporting readers also accept the valid legacy layout with no Antigravity component.

Use the same Chuck release transaction code for bootstrap, update, reuse and rollback. Install a
checksum-verified copy of the capable Chuck executable in the application root outside version
directories. Publish its immutable path and digest from the verified archive together in one
durable selection record. The stable `bin/chuck` resolves `update` (including check and rollback)
to this executable independently of `current`, checking its type, contained physical path and
digest before dispatch. Invoke the checked physical file. Chuck appends new writer files and
changes the selection by atomic replacement, so an in-flight dispatch keeps a complete writer.
Extend R38's provider write boundary to protect the writer, its selection record, the shim and
their directory entries. Other application commands still enter the selected version's physical
wrapper. A supporting version's direct update entry delegates to the writer of the application
root that physically contains it and refuses an override that names another root. The supporting
installer uses that writer once provisioned. Bind the writer to the shim's application root.
Writer selection and recovery run independently of provider selection and never invoke a provider.
A missing or invalid writer refuses mutation and directs
the operator to the supporting installer. Under the same lock the installer can restore the
selected writer's exact bytes from its verified archive and resume recovery. A missing or corrupt
identity record that cannot be reconciled gets the explicit recovery error below. An application
rollback never downgrades the writer. A later writer replacement requires a newer admitted Chuck
release and compatibility with the existing records and verifier policy. Settle pending work and
validate the candidate, including same-version reuse checks, before changing the writer selection.
A refused reinstall leaves the writer generation and both pointers alone. Publish any replacement
with its archive-verified identity so interruption leaves a complete writer or the explicit repair
path. Before any mutation or recovery, the writer checks its selected identity again under the
install lock. A stale dispatch exits with retry guidance before changing state.

Keep the effective `current` and `previous` in the writer's application-root state, separate from
the pair addressed by the old binary. At cutover, under the same lock, validate and copy the
legacy selection into the writer's state. Accept absent `previous` and accept absent `current`
only on a fresh install with neither pointer. Refuse malformed, duplicate or unresolved legacy
pointers. For an existing legacy destination, check contained version paths, the supported legacy
layout and version/target manifest, and absence of the Antigravity declaration and payload.
Record the legacy physical root, manifest, wrapper and Chuck executable identity as an installed
baseline. Recheck that baseline before promoting a legacy destination. Its provenance is the
already installed legacy release. Archive-verified identity is mandatory for supporting releases
and any incoming archive reused at the same version. Leave the old pair and the physical version
roots in place. After validating the incoming archive and any same-version directory, durably
provision the writer and seed pair, then record the sealed cutover seed before atomically
installing the new shim at its existing path. Require durable shim publication
before changing the seeded pair. Before the cutover seed is sealed, bootstrap retry may rebuild
the unpublished seed from the legacy pair. After sealing, the bootstrap always resumes from
the writer's recorded seed or its later committed pair, including if the shim was never published,
was lost, or was replaced. It reports the resumed selection if the old shim still dispatched to
a different legacy selection. An interruption before shim publication leaves the old command
usable until bootstrap retry publishes the new shim. The old binary cannot address the
effective pair, even if a legacy command was already dispatched before cutover. The stable command
and supporting installer are the supported mutation entrypoints for the converted root. A legacy
installer targeting that same root could replace the shim. The supporting installer restores it
from the recorded cutover without importing legacy pointer edits.

Under the install lock, validate the incoming archive, retained identity and destination as
applicable. Persist an intent with the old and proposed pairs, including pointer absence and
verified release identities, before any pointer change. Rename and sync `current` first as the
commit point, then settle and sync `previous`, and durably clear intent after readback. A verified
same-version reuse of current preserves the pair. On restart or uncertain write, the same writer
locks the tree and reads the intent and raw pointers before consulting `previous` as a destination.
If `current` still selects the original identity, settle the original pair. If it selects the
verified committed identity, settle the proposed pair, including when the predecessor now runs
ordinary commands. Check that the observed pointers match a possible partial publication from
this intent. On an unexpected selection, corrupt intent or failed identity check, fail closed
with the effective selection if known, keep the intent and refuse another transition. Identify
the unreconciled record or identity and direct the operator to a separate application root
if needed to regain a working install. Preserve the affected tree. Equal pointer names alone
cannot establish the pair. Report the settled pair and finish that invocation's recovery
without applying another requested transition. A recovery-only `release install` returns a
distinct non-success status to the bootstrap shell with the settled pair and retry action. The
shell only reports installation and starts the dashboard after actual activation. Intent and
pointer publication sync the relevant parent directories (INV §§5/9/15/23/24).
Ordinary `--check` stays read-only and reports the active
release and any pending recovery with the repair action. It reads pending state before any release
manifest, so pending recovery reports the raw selection, marked unverified when needed, and the intent. If output is lost after intent clearing,
the operator checks the effective selection before requesting a distinct rollback.

Exercise FS-10.A16 from actual predecessor code and stable shim, with dummy-only releases and
disposable roots. Check the legacy archive refusal before stage reuse, the supporting bootstrap,
writer and ordinary-command dispatch by executable identity, refusal without pointer changes,
and crash recovery by independent on-disk readback. Fixtures qualify the transaction only.

### Ubuntu release targets

**R40 — Resolve the release target once.** For FS-10.R30–R33 extend R13–R17,
R21 and R30 with the following targets. Preserve the existing Mac archive and public
`manifest.json` for already installed clients. Keep the public manifest schema and
`chuck-<version>-<target>.tar.gz` naming. Linux begins at R39's supporting layout.

| Host | Target | Node and npm platform | Public manifest |
| --- | --- | --- | --- |
| Darwin arm64 | darwin-arm64 | darwin-arm64 | `manifest.json` |
| Ubuntu x86_64 | linux-amd64 | linux-x64 | `manifest-linux-amd64.json` |
| Ubuntu aarch64 | linux-arm64 | linux-arm64 | `manifest-linux-arm64.json` |

Use one target definition in `internal/release` for assembly inputs, package names,
`BundledRelPath`, required layout, verification, version identities and GitHubFetcher.
Generate or contract-test the standalone installer's corresponding mapping. Match Linux
`uname` and Ubuntu `ID=ubuntu`, `VERSION_ID` 24.04 or 26.04 from os-release before
bootstrap download. Check the local Go OS/architecture and supported distribution for
release installation and updates. Keep source builds independent. Reject missing or
ambiguous identities, tag/version, archive name, internal/external target or layout
disagreement. Never fall through to the Mac manifest or another CPU. A missing platform
asset is distinct from “up to date”. A missing manifest and a missing archive both name the
platform and `--version`; neither is a network failure. Each metadata document is one JSON
value with no repeated field at any depth, compared without case, and nothing after it. Keep
previously supported Mac installer, writer and legacy archive paths under R39.

**R41 — Assemble a runnable private stack per CPU.** Build on matching Ubuntu
24.04 systems with CGO, SQLite FTS5 and the same embedded UI sources. Test those exact
archives on both releases. Pin and verify each Linux distribution of R14's Node version
by digest. Use the existing npm lock, patch checks and official adapters with the matching
glibc Claude SDK package and Codex platform package, including required vendor helpers.
Derive fixed executable paths from the inspected pinned payloads. Confirm correct ELF
machine, executable permissions, dependency availability, version probes and adapter
startup on the target. A lockfile entry alone cannot qualify a bundle. Fail assembly on
an absent or incompatible dependency. Reject Antigravity component input, declaration or
payload for Linux. Keep R38's Mac gates and the Installed/Bundle resolver shared across
auth, probes, Settings, chat, terminal, resume and sidecars.

**R42 — Bootstrap and recover under one release owner.** Extend TS-05.R12's
checksum, credential and private-root rules to Ubuntu. Use FS-10.R33's default root in
both bootstrap and Go, honor the same `CHUCK_APP_ROOT` override and resolve the same
physical tree. Reject overlap with Chuck home, foreign target trees and unsafe or conflicting
destinations before modifying them. Beyond empty layout directories, a tree is Chuck's only with
an empty regular `install.lock` or a cutover seed, and `bin/chuck` only with a seed or the
stable shim's exact form. Clean only staging entries whose whole contents are Chuck's own files,
by name and never recursively. Without its seed, a tree whose pointers, pair, intent or shim
show an earlier cutover is refused unchanged with restore guidance; a first install interrupted
before sealing continues. Update, rollback and installation share these checks before any lock,
layout write or recovery. Check Bash, curl, tar, gzip, core utilities, findutils and util-linux
flock up front. Keep the same private `install.lock` inode across shell and Go operations.
Hold a nonblocking exclusive flock through bootstrap and R39 handoff. Pass the open
descriptor through each Ubuntu writer delegation, including Go child processes. Verify
the descriptor against the physical lock file and claim or confirm the exclusive flock
before mutation. A flag or environment marker alone conveys no authority. Parent death
must leave the final writer protected until it exits. Preserve interactive input and
piped mode across re-exec. Close all lock descriptors and clear handoff markers before
dashboard startup. No parallel Linux writer.

Check the requested version, target, archive basename, size and SHA-256 against the
matching published metadata before extraction. Verify the archive's fixed bootstrap
entry is a regular executable in private staging before invoking it. Use Ubuntu's
`sha256sum` in bootstrap and a fixed system path for digest verification in the stable
shim. Preserve Mac `shasum`. Clean up private temporary downloads and use same-filesystem
staging for activation. Reverify the incoming archive in Go. Apply R39's verified writer,
selection, intent, sync, recovery-only exit and repair rules unchanged, starting with an
empty pair on fresh Ubuntu. Validate target and version on retained destinations and
writer admission before mutation. Keep physical runtime roots pinned for live processes.
Leave a conflicting command accessible and print the absolute shim path. For Bash use
one consented, escaped `~/.bashrc` entry when applicable. Preserve other profiles.

**R43 — Use host capabilities for Ubuntu setup.** Retain the local listener
and Host/Origin checks (TS-05.R23), phone guard and authentication boundaries. Separate
dashboard readiness from a browser launch attempt. Start via the verified physical
wrapper selected by this activation, even if a later update repoints the stable shim.
Report an already running dashboard separately with its actual port and explicit
restart guidance. Never attribute a prior process to the newly installed version.
Before opening or directing the user to a URL, bound the readiness wait and confirm
Chuck's existing `GET /api/health` status and version on the actual loopback port
without redirects. A PID check alone is insufficient. `dashboard open` and `dashboard start` confirm a recorded
dashboard the same way.
Looking for a running dashboard writes nothing to Chuck home; startup writes belong to the
dashboard that starts. Bound the browser launch attempt.
With no graphical session or a failed or timed-out opener, report the actual loopback
address and a local-only SSH forward example using
that port. A failed dashboard start gives the retry command and log path instead. Preserve
the no-start and non-interactive paths. Do not start a tunnel or change remote settings.

Gate the shared Browse control on the serving host's macOS picker support (a flag on
the desktop HTML entry suffices). Never infer it from the browser OS. Keep editable
primary and additional paths in onboarding and Settings. On Ubuntu a direct picker
request uses TS-03.R26's existing unavailable launch failure without invoking AppleScript.
Use existing Finder, keep-awake and terminal capability checks throughout. Keep platform
guidance accurate on desktop and phone. No new public API, provider protocol, runtime
driver, database migration or retention behavior.

**R44 — Prove the published artifacts.** Extend the release workflow with
native Linux jobs for both CPUs and retain the Mac checks. Build from one revision and
version. Before publication, a single collecting job checks the complete set of three
archive/manifest pairs and one installer, retaining R36 and existing publication triggers.
Reject missing, duplicate or mismatched assets. Exercise previous Mac metadata lookup.
Use disposable roots and independently check tag, archive bytes, architecture, embedded
build tags, FTS search and executable identities. Test the shipped shell installer and
stable shim against release-shaped fixtures, including crossed manifests and missing
Linux assets, lock contention against Go, a stale lock marker, parent death during
delegation, failure before and after commit, lost result and detached restart. Race
another update between activation and launch. Check a prior dashboard on a custom port
and prove a running dashboard cannot block a later update. Exercise delayed readiness,
a foreign listener and a stuck opener. Never mutate real installations.

Exercise FS-10.A17–A19 with packaged installation, fake-provider and transaction checks
on all four Ubuntu combinations. Labelled stand-ins on PATH and in the bundle's place identify
the executable Chuck selected while the installed command covers a project by path, each provider's
chat, Stop and Resume from both sources, a terminal, messages and a dependent task. Verify the desktop and headless paths on each CPU,
including a browser on a different client OS. Run a Mac regression for existing controls.
Use R31's four authorized provider/source combinations once across Ubuntu, covering both
providers on each CPU and both CPU bundles in automated probes. Record OS, CPU, versions,
source and outcome. Keep signed-in evidence distinct from fixtures. Update README, operator
and development instructions, release verification and platform claims together.

When a job in the release run fails or is cancelled, the run summary names and links that job and
says whether GitHub never provided a runner, the job ended before any step ran, or a named step
failed. It includes GitHub's own annotations, because a job without a runner has no log. The
operator can produce the same report for any attempt. Reporting never replaces a required job or
permits publication.

### Ubuntu on WSL 2

**R45 — Use the Ubuntu distribution as the host.** FS-10.R34–R36 extend
R40–R44. Reuse the exact Ubuntu installer, Linux assets, target checks, application
root, stable writer and update transaction. No additional release artifact, Windows
helper, service, WSL configuration edit or dependency on Windows executable interop.
Document [Windows setup](https://ubuntu.com/wsl/docs/latest/howto/install-ubuntu-wsl2/)
separately from the Ubuntu shell commands. Show `wsl --list --verbose`, selection
with `wsl --distribution <name> --user <user>`, and verification of the Ubuntu version,
architecture and home inside that shell. Do not assume a default distribution or
that a shell profile was applied. Include the absolute shim path for repeat starts.

Keep Chuck state, release locks, projects and worktrees on the distribution's Linux
filesystem for qualification. Explain `~/src`, Linux mount paths and Windows path
syntax without converting stored paths or changing mount policy. Preserve TS-04.R71/R75
selection precedence. WSL can append Windows directories to PATH. For implicit provider
and adapter discovery on WSL exclude Windows drive mounts, including symlinks resolving
there, so a Windows npm launcher cannot win ahead of an installed Linux CLI. Apply
the same check to bare-name lookup. An explicit unsupported Windows executable or
mounted Windows launcher gets the existing invalid-selection repair without falling
through. Use the same Windows drive exclusion for TS-04.R71's login-only command
overrides in `internal/cli/auth.go`. If the mount table cannot be read completely,
refuse installed selection and login overrides until a fresh read succeeds.
Preserve Linux login commands, Bundle isolation,
configured overrides and the user's PATH. Do not scan Windows
profiles, route sign-in through a Windows shell or transfer credentials.

**R46 — Describe Windows access from Linux evidence.** For FS-10.R35,
use WSL distribution/environment or Microsoft WSL kernel markers for local guidance
only. They establish neither the host Windows version nor access from Windows.
Use the R43 readiness check and TS-01.R55 owner evidence. On WSL print the actual
`http://127.0.0.1:<port>/` for a Windows browser even with a graphical session.
Manual opening replaces installer browser automation and SSH instructions there.
Keep no-start installs quiet about readiness. On restart show how to obtain the
running port again. Never claim that Windows opened or reached the page.

Document the separate [Windows localhost check](https://learn.microsoft.com/en-us/windows/wsl/networking)
and troubleshooting for disabled forwarding or a conflicting host port. Compare
the intended distribution and session before using a page. If needed show how to
choose an unused port with `chuck dashboard start --port <port>` at the next
explicit start. Never stop an unknown listener, bypass TS-05.R1/R23, expose a VM
address, change firewall rules or install a port proxy. Leave phone pairing separate.

**R47 (planned) — Validate the WSL boundary.** For FS-10.A20–A21, record Windows
and WSL versions, distribution, CPU, Linux artifact digest and browser. Exercise
both Ubuntu versions on both Windows 11 architectures with the same R44 archives.
Use isolated homes. Test the published command sequence, a second non-default
distribution, port conflicts, forwarding unavailable, WSL with and without a display,
scripted installation, update and rollback. Verify Windows browser REST, SSE,
terminal WebSocket input, approval, file save and reconnect against Linux state.
Use marker executables to prove provider choice with a Windows PATH entry first,
symlinked shims, explicit provider and login overrides and Bundle. Keep authorized
live-provider evidence separate.

Close the browser during work, reconnect, then terminate only an isolated test
distribution mid-turn and restart it as the same user. Never shut down all
distributions. Compare persisted history, task owner and provider input counts before
and after. Include Linux process tests for stale and reused PIDs, unverified legacy
records, corrupt record recovery, competing starts, failed bind, Stop during replacement,
offline reindex and lock release after abrupt exit. Substitute another same-version
dashboard between discovery and connection, including on redial, and assert that it
receives no command. Confirm no unrelated signal, command routing,
duplicate process or prompt. Ubuntu CI alone cannot certify Windows access.

**R48 — Reuse the fake ACP build and isolate execution.** Extend R9 and R35 for
TS-01.R56–R64. Runtime and server test binaries each lazily build the standard fake ACP peer
once in a suite-owned temporary directory. Synchronize first use and retain build failure
diagnostics for every caller. Never cache a test's temporary path. Give each caller a private
executable copy with the required name and mode. Keep child processes, writable files, homes,
provider overrides, wire logs, stores and cleanup local to their tests. Use inert provider
selection and isolate ambient runtime roots. Preserve terminal bootstrap dispatch before suite
setup and existing driver fixtures. Clean suite resources after tests finish and before exit,
including failed runs. Exclude distinct toolchain, tag, packaging and live-provider evidence.

Compare identical repeated groups before and after, recording actual build counts, warm timings
and failures under ordinary, race and shuffled execution. Exercise no users, first caller
cleanup, concurrent callers, private executable mutation, build failure and suite exit. Retain
independent process, wire, store and rollback observations. No speedup threshold replaces
isolation or existing integration coverage.

### Provider-free release archives

**R49 (planned) — Package the adapter stack alone.** For FS-10.R41 supersede provider
payload and matrix requirements in R13–R17, R31–R32, R37–R41 and R44. Keep private Node,
both pinned ACP entry points, patches, SDK JavaScript and required libraries. Remove the direct
Codex CLI pin and regenerate the release lock. Inspect transitive dependencies after npm ci.
Exclude provider wrappers, platform packages, native executables, helpers, resources and their
bin links from the stage before archiving, including Claude SDK platform packages. Preserve
required optional libraries. Remove provider payload inputs from assembly, package flags,
manifest generation, requiredLayout, npm launcher generation and component checks. Remove
Antigravity distribution fixtures, assembly and activation gates. Preserve installed agy tests.
On Ubuntu, ordinary CI stages the locked adapters and runs the same zero-fuzz patch sequence,
SHA-256 checks and adapter contract tests as release assembly.
Check the extracted tree and component inventory on each target, including nested dependencies.
Exercise both patched entry points with external fake providers, no global Node, and missing CLI
paths. Record archive and expanded bytes against the previous target. Keep the existing public
manifest, checksum, platform, extraction, permissions and private runtime checks.

**R50 (planned) — Keep release ownership across the layout change.** A preceding writer's
VerifyLayout and internal manifest checks require both CLI files and versions. Use the new
verified installer's candidate binary under the existing lock for the first upgrade. No dummy
files or placeholder versions. Keep R39's stable writer, admission, recovery and pointer protocol.
Use the common required stack for all layouts and enforce the complete previous layout when
checking previous releases, distinguishing formats by an explicit new internal manifest layout
identifier. Reject unknown formats, mixed inventories and missing required components. Bind
the layout check to verified archive contents and reuse existing admission integrity checks.
Preserve legacy admission identities. Never change the selected writer to a predecessor on
rollback. In internal/cli/release.go, exempt only a verified first transition from an older
selected writer to the newer provider-free layout from normal converted-install delegation.
Under the same lock verify candidate archive, internal layout, incoming executable identity and
selected writer before the exception. Use InstallWithLock's existing recovery path for prior
intent. Return recovery-only exit 4 before staging a new transition when recovery acts. Preserve
exact writer repair and normal delegation otherwise. Test predecessor refusal and entry using actual
packaged commands in isolated roots, then rollback, restart and forward update under the new
writer. Inject interrupted staging and pointer publication under the existing recovery harness.

**R51 (planned) — Qualify installed providers.** Replace every bundled CLI row with the
corresponding installed run, deduplicating identical rows. Preserve R31's bounded journeys,
R37's patch evidence and R44's host coverage. Record one current installed Claude Code and
Codex per required target with exact versions and adapter identities. Exercise missing →
external installation → refresh → retry and update → refresh → new process. Use deterministic
old/unknown CLI fixtures for TS-04.R149, including recognized rejection, conflicting advertised
support, late replies and failed resume. No historical live matrix. Keep outstanding signed-in
checks visible until evidenced.

**R52 (implemented) — Before each release run the real Antigravity model check.**
On the Mac release host verify the latest stable agy for that platform against
Google's manifest and signature in temporary storage. Exercise FS-09.A75 with
isolated homes and a placeholder API key. Record CLI version, discovery count,
launch and load results. Require command success and an explicit pass from
`TestInstalledAntigravityModel` before tagging. A skip or no match fails the
release check. Never install over the
operator's CLI, use personal credentials or send a paid prompt. Keep ordinary Go
tests offline and retain separate signed-in and WSL2 acceptance.

## 3. Interfaces & data shapes

The canonical commands are below; select the applicable ones through R5 and [completion checks](../../features/CHECKS.md) rather
than running this list as a sequence:

```sh
make check-specs
make test
cd ui && npm test && npm run build
make dist
```

Phone UI work checks the rendered view, which jsdom cannot see (INV §13):
`cd ui && node scripts/phone-render.mjs [transcript.json] [out.png]` serves the phone entry through
Vite with every `/api` call and the event stream stubbed, opens an agent conversation at iPhone 13
size in Playwright Chromium, and writes a full-page screenshot. It needs no Chuck server or paired
device and is a development aid, not part of closure.

The exact required checks for work/review roles are defined by
[completion checks](../../features/CHECKS.md) and the applicable skill; this spec owns what each
shared target guarantees.

## 4. Invariants

- **INV §6:** build/capability claims cover every runtime variant advertised.
- **INV §7:** both FTS5 and fallback readers are tested.
- **R11 — Generated output has one source.** A generated file is updated only through its generator,
  and CI/tests detect stale or hand-edited outputs where practical.

## 5. Deviations & open decisions

- Credentialed Claude, Codex, and OpenCode acceptance remains manual/gated. Specs label
  affected claims rather than treating fake-provider success as real-provider certification.
- Release/install documentation has historically drifted from actual optional adapter and shell-tool
  prerequisites; README, source-install, and release-installer changes must now be reviewed against
  R12–R22.
- The shipped macOS MVP has no signing, notarization, Homebrew formula, Intel build or Windows
  archive. R40–R44 add Ubuntu archives, implemented 2026-12-24; their hosted, desktop and provider
  evidence is [owed](../../features/ACCEPTANCE-GATES.md#ubuntu-lts-releases). TS-05.R12 records the delivery-trust limitation rather than implying a
  publisher-authentication guarantee.

## 6. Traceability

- WSL (R45–R47): `internal/wsl`, `internal/backend/providerexec`, `internal/runtime/chat.go`,
  `internal/cli/{auth,dashboard,release_launch}.go`, TS-01.R55 and the
  [Windows acceptance matrix](../../features/ACCEPTANCE-GATES.md#wsl-2).

- Architectural release readiness (R36): `fix`, `architectural-review` and
  release skills, `scripts/check-architectural-review.mjs`, real-Git fixture tests in
  `scripts/check-architectural-review.test.mjs`, and release CI. Research/forward checks are in
  `docs/archive/reviews/workflow-skills-2026-10-20.md`.
- Purposeful test authoring (R35): the `write-tests` skill and its work/fix triggers.
  Skill forward-testing and source
  research are retained in `docs/archive/reviews/workflow-skills-2026-10-20.md`.
- Local UI verification (R3–R5/R8): `ui/scripts/verify.sh`, `ui/package.json`,
  `ui/vitest.config.ts`, `Makefile`, `install.sh` and hosted CI.
- Operator closure (R34): `internal/cli/operator_contract_test.go`, the family wire tests,
  `operator_follow_test.go` and `operator_process_test.go`; the latter builds the executable
  and uses an isolated real loopback server/fake ACP. Focused race checks verify observer cleanup.
- Source toolchains/targets and the optional Claude adapter: `go.mod`, `ui/package.json`, `Makefile`,
  `install.sh`.
- Release assembly/installer/update: `scripts/release/`, `internal/release/`, `internal/cli/`,
  `.github/workflows/release.yml`, `internal/cli/{installer,release,update,auth}_test.go` (FS-10).
- Ubuntu targets (R40–R44): `internal/release/{target,destination,lock,assets}.go` with their
  tests, `scripts/release/{assemble,check-runtime,verify-ubuntu}.sh`,
  `scripts/release/{test-adapter-startup,test-packaged-journey,fake-provider}.mjs`,
  `internal/release/ownership_test.go`, `internal/cli/release_launch_test.go`,
  `internal/cli/{installer,installer_recovery}_linux_test.go` and the `assemble-ubuntu`, `verify-ubuntu` and `publish` jobs in `.github/workflows/release.yml`.
- Symlink-free npm command packaging preserves package-relative module resolution:
  `TestCreateArchiveKeepsSymlinkedCommandTargetContext`.
- Private Codex CLI pin (R22): `scripts/release/package.json` + lockfile declare `@openai/codex`
  directly, `scripts/release/assemble.sh` validates the single resolved package and executable before packaging, and
  `requiredLayout`/`verifyInternalManifest` in `internal/release/manifest.go` enforce it; the wrapper
  supplies the same executable to the adapter through its documented `CODEX_PATH` override. Proven
  by `TestPrivateCodexResolvesWithoutGlobalInstall`, `TestRequiredLayoutAndManifestComponentsAgree`,
  and `TestAuthCommandIsPresentForEveryProvider`.
- Spec lint: `scripts/check-specs.sh`.
- Live code-review findings cite an existing numbered class in the invariant appendix or record
  `(no invariant class)`. Spec lint checks cited class numbers; reviewers establish applicability.
- Each role owns its procedure in matching Claude and Codex skills. Under `make check-specs`,
  `scripts/check-skills.py` checks provider parity, skill metadata and nonempty instructions.
  Review changes to role decisions with representative examples.
- CI: `.github/workflows/ci.yml`.
- Release failure report (R44): `scripts/release-diagnostics.mjs` with its test and captured
  responses in `scripts/testdata/release-runs.json`, and the `diagnose` job in
  `.github/workflows/release.yml`.
- Fake integration peer: `internal/runtime/testdata/fakeacp`, server integration tests. Its
  `stress_stream` scenario (`FAKEACP_STRESS_CHUNKS`, `FAKEACP_STRESS_CHUNK_BYTES`,
  `FAKEACP_STRESS_DELAY_MS`) drives `scripts/stress-fixture`, the manual multi-tab fixture that
  reproduces browser connection-pool starvation on a same-origin dashboard; it is run by hand
  (`go run ./scripts/stress-fixture`) and has no `make` target because it needs a real browser.
- Generated UI guard: `.claude/hooks/guard-edit.sh`; twin-skill/spec feedback in
  `.claude/hooks/post-edit.sh`.
