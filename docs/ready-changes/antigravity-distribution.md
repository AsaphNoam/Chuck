# Offer an explicit bundled Antigravity runtime

**State:** Waiting to start

**Why:** Complete the operator-requested Antigravity expansion.

**Relevant requirements:** [FS-09.R99/R101/A67/A69](../specs/features/FS-09-backends.md#expanded-antigravity-support),
[TS-04.R137/R138](../specs/tech/TS-04-integration-protocols.md#antigravity-integration-by-operation),
[TS-06.R38](../specs/tech/TS-06-build-test.md#2-design--constraints), FS-09.R68/R75/R88,
FS-10.R24. INV §§1–6, 8–12, 15, 17, 20, 22–24.

## Outcome

On release targets with an approved distributable runtime the operator can explicitly select Bundled
Antigravity. Installed remains the default and is independently selectable. Settings identifies the
selected source and version; a missing or incompatible selection gives a repair without silently
switching sources.

## Included work

Implement the backward-readable catalog encoding, staged assembly, manifest compatibility and
shared resolver/Settings integration. Use only Chuck-owned dummy executables and archives,
fake ACP, and disposable Chuck, application and provider homes for fixture qualification. The
fixture harness exercises the ordinary admission paths with fixture identities. Keep those
identities and any fixture receipts outside the production allowlist and release archive.

Implementation touches internal/backend/providerexec, internal/release, scripts/release/assemble.sh
and provider source/repair controls.

## Dependencies

Independent Sol 6.2 High design verification of AGY-DISTRIBUTION-DESIGN-1 and
AGY-DISTRIBUTION-DESIGN-2 is pending. Resolve the review before starting implementation.

The release owner needs documented redistribution authorization and a pinned official artifact
for `darwin-arm64` before assembling a real archive. Other targets are outside this release scope.
The provider qualification operator owes the pinned updater and write-protection evidence and
separate signed-in compatibility and operation receipts before enabling real Bundled routes.
Public release is a separate operation.

## Lifecycle and recovery

| Event | Next state and durable owner | Observable result |
| --- | --- | --- |
| Explicit source save succeeds | Catalog writer atomically persists the selected mode and other catalog fields in one v2 document. | Settings shows the selected source. Subsequent starts use it and existing processes continue from their admitted release. |
| Save conflicts or fails | The catalog writer retains the previous committed state on a pre-commit failure. On uncertain durability it reloads and reconciles the document before acknowledging or retrying. | Edits remain available for repair or reload. No provider process starts on the strength of an uncommitted choice. |
| Restart into a pre-feature release, then edit and save | The older catalog writer loads the v2 document and preserves the marker with its row through unrelated Settings changes. Deleting the row drops the marker. | Rollback guidance explains that the older release uses Installed and identifies the compatibility entry. Settings opens with existing definitions. |
| Restart into a supporting release after downgrade | The catalog reader uses the latest saved rows and restores Bundled on its surviving opted-in backend. | Downgraded edits are visible. Bundled remains selected even if currently unavailable. A recreated backend without the original marker defaults to Installed. |
| Stage, activate or reuse a verified release | The locked installer owns the immutable staged identity and publishes pointers only after validation. | A new dashboard selects that release. The running dashboard stays bound to its own release. |
| Stage or pointer publication fails, is interrupted, or has a competing caller | The winning installer owns staging and pointer recovery. The prior pointer pair survives pre-commit failure. Recovery settles an uncertain commit under the lock before another transition. | The stable command resolves to a complete verified version. Report the effective version or explicit recovery error. A contender leaves the tree alone. |
| Rollback destination verifies or fails verification | The locked installer restores a verified target. An invalid target leaves both pointers alone. | Verified legacy rollback discloses Installed behavior. A damaged retained bundle gives Chuck repair guidance. |
| Bundled start or native update is blocked | The saved source and release identity remain with their owners. Start preflight refuses unavailable or changed bytes. The protected child cannot update the managed runtime. Late Switch failure uses exact-source rollback through the existing generation owner. | Settings or the requesting operation shows the failing source and an explicit repair. A failed exact-source restoration preserves recoverable history. |

## How we will know it works

- **Catalog round trip (FS-09.A69).** Save Bundled with the new release, roll back to the real
  preceding Chuck reader, open Settings, save edits in the same and in another backend, then
  restart into the new release. Run against v0.29.0 and the actual predecessor if different.
  Compare the complete saved catalog and effective source at every step. Exercise delete/recreate,
  explicit Installed, stale saves and writes interrupted around commit with an independent
  readback from disk.
- **Release identity (FS-09.A67).** Use recorded hashes from dummy inputs as the oracle. Verify
  that the package, newly staged and retained releases run only the correct bytes. Inject missing,
  undeclared, wrong-architecture, linked and byte-replaced payloads, conflicting same-version
  archives, a failed pointer write and competing installers. Roll back to both a legacy manifest
  and a known bundled release. Check full pointer state, protected bytes and the running
  dashboard's physical root after each transition.
- **Process admission (FS-09.A67).** Observe exact executable, environment and attempted writes
  from the dummy process at Settings checks, `chuck auth` probe/login, model import, qualified
  usage, ACP and terminal starts. Check explicit native-update simulation and background child
  attempts, a conflicting updater value at every environment layer, sparse PATH, Installed
  overrides and updater settings, and fake sign-in sentinels. Exercise Resume, both Switch
  directions and exact source rollback. Cover ordinary lifecycle effects through existing
  fixtures, including archive/Stop/Resume, composed inputs, PTY drain, recipient exclusions, turn
  boundaries, reconciliation, hooks and teardown (INV §6).
