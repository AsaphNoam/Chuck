# Offer an explicit bundled Antigravity runtime

**State:** Fixture implementation reviewed. Independent review of `b3d0026f` verified the
operator-approved v0.29.0 database limit and closed AGY-DISTRIBUTION-STATE-1 by operator decision.
[Production gates remain open](../features/ACCEPTANCE-GATES.md#antigravity-distribution-activation).

**Why:** Complete the operator-requested Antigravity expansion.

**Relevant requirements:** [FS-09.R99/R101/A67/A69](../specs/features/FS-09-backends.md#expanded-antigravity-support),
[TS-04.R137/R138](../specs/tech/TS-04-integration-protocols.md#antigravity-integration-by-operation),
[TS-06.R38/R39](../specs/tech/TS-06-build-test.md#2-design--constraints), FS-09.R68/R75/R88,
[FS-10.R24/R28/R29/A16](../specs/features/FS-10-macos-installation.md).
INV §§1–6, 8–12, 15, 17, 20, 22–24.

## Outcome

On release targets with an approved distributable runtime the operator can explicitly select Bundled
Antigravity. Installed remains the default and is independently selectable. Settings identifies the
selected source and version; a missing or incompatible selection gives a repair without silently
switching sources.

## Included work

Implement the backward-readable catalog encoding, staged assembly, manifest compatibility,
stable release writer and shared resolver/Settings integration. The first upgrade from the
pre-feature layout uses the supporting release's documented installer. After the cutover,
the stable command retains update and rollback ownership even when application commands enter
the predecessor. Use only Chuck-owned dummy executables and archives,
fake ACP, and disposable Chuck, application and provider homes for fixture qualification. The
fixture harness exercises the ordinary admission paths with fixture identities. Keep those
identities and any fixture receipts outside the production allowlist and release archive.

Implementation touches internal/backend/providerexec, internal/release, scripts/release/assemble.sh
and provider source/repair controls.

## Dependencies

AGY-DISTRIBUTION-DESIGN-1 was independently closed in `56cbb7c8`.
Independent verification in `bf0c00cb` closed AGY-DISTRIBUTION-DESIGN-2 and cleared fixture work.

The release owner needs documented redistribution authorization and a pinned official artifact
for `darwin-arm64` before assembling a real archive. Other targets are outside this release scope.
The provider qualification operator owes the pinned updater and write-protection evidence and
separate signed-in compatibility and operation receipts before enabling real Bundled routes.
Public release is a separate operation.

The tagged predecessor completed the catalog round trip using a disposable database it could
read. The same-home fixture separately verified that v0.29.0 refuses a database migrated past
its supported version and the stable command can return to the supporting release. See the
[compatibility decision](../features/HANDOFF.md#antigravity-predecessor-state-compatibility).

## Lifecycle and recovery

| Event | Next state and durable owner | Observable result |
| --- | --- | --- |
| Explicit source save succeeds | Catalog writer atomically persists the selected mode and other catalog fields in one v2 document. | Settings shows the selected source. Subsequent starts use it and existing processes continue from their admitted release. |
| Save conflicts or fails | The catalog writer retains the previous committed state on a pre-commit failure. On uncertain durability it reloads and reconciles the document before acknowledging or retrying. | Edits remain available for repair or reload. No provider process starts on the strength of an uncommitted choice. |
| Restart into a pre-feature release with compatible state, then edit and save | The older catalog writer loads the v2 document and preserves the marker with its row through unrelated Settings changes. Deleting the row drops the marker. | Rollback guidance explains that the older release uses Installed and identifies the compatibility entry. Settings opens with existing definitions. |
| Restart v0.29.0 after the supporting release migrated the same home beyond v0.29.0's supported schema | The predecessor refuses dashboard startup. The stable writer remains available and application rollback leaves the database and catalog intact. | The state-version error remains visible. Use the stable command to return to a compatible release. |
| Restart into a supporting release after downgrade | The catalog reader uses the latest saved rows and restores Bundled on its surviving opted-in backend. | Downgraded edits are visible. Bundled remains selected even if currently unavailable. A recreated backend without the original marker defaults to Installed. |
| Pre-feature stable updater receives a supporting archive | The predecessor's layout check refuses before staging/reuse. The predecessor retains its pair. | The operator follows the release's first-upgrade installer instructions. |
| First upgrade from the predecessor, including interruption during cutover | The incoming archive's verified Chuck installer holds the existing lock. It seals the seeded pair and its independent writer before publishing the shim. Once sealed, the cutover record survives interruption, shim loss and legacy pointer changes. | The old command can still dispatch to the predecessor before shim publication. Bootstrap retries complete the recorded cutover and report the selected release. Running dashboards keep their physical roots. |
| Stable command updates, reinstalls or rolls back, including with predecessor current | The independent locked writer validates archive, staged identity and destination as applicable. A conflicting same-version directory or altered destination leaves both pointers alone. A verified transition records its intent then commits `current` and settles `previous`. | The predecessor handles normal commands only. Verified downgrade discloses Installed behavior. A refused destination gives Chuck repair guidance. |
| Pointer publication is interrupted before `current` changes or after `current` changes but before `previous` settles | The independent writer, also reachable via the supporting installer, validates the intent and observed pointers under the same lock. It restores the original pair before commit or settles the proposed pair after commit. A mismatch leaves the intent for repair. A contender leaves the tree alone. | A retry reports the effective pair or a recovery error. It cannot unintentionally undo a committed downgrade. Check-only reports pending recovery. |
| Writer replacement, loss or invalid identity, or shim loss | The supporting installer verifies a capable replacement and resumes the recorded cutover or pending transition. A delayed writer must match the selected identity under lock before acting. | A stale writer refuses with retry guidance. The repair reports the selected release and whether recovery completed. An unreconciled pair gives the separate-root recovery action. |
| Bundled start or native update is blocked | The saved source and release identity remain with their owners. Start preflight refuses unavailable or changed bytes. The protected child cannot update the managed runtime. Late Switch failure uses exact-source rollback through the existing generation owner. | Settings or the requesting operation shows the failing source and an explicit repair. A failed exact-source restoration preserves recoverable history. |

## How we will know it works

- **Catalog round trip (FS-09.A69).** Save Bundled with the new release, roll back to the real
  preceding Chuck reader, open Settings, save edits in the same and in another backend, then
  restart into the new release. Use a disposable database the tested predecessor supports. Run
  against v0.29.0 and the actual predecessor if different.
  Compare the complete saved catalog and effective source at every step. Exercise delete/recreate,
  explicit Installed, stale saves and writes interrupted around commit with an independent
  readback from disk.
- **Release identity (FS-09.A67).** Use recorded hashes from dummy inputs as the oracle. Verify
  that the package, newly staged and retained releases run only the correct bytes. Inject missing,
  undeclared, wrong-architecture, linked and byte-replaced payloads, conflicting same-version
  archives, a failed pointer write and competing installers. Roll back to both a legacy manifest
  and a known bundled release. Check full pointer state, protected bytes and the running
  dashboard's physical root after each transition.
- **Predecessor updater and recovery (FS-10.A16).** Install a build of `79bd249a` with dummy
  release components in a disposable application root, retaining its actual wrapper, shim, updater
  and stage/reuse logic. Feed the real command local dummy metadata and archives at its download
  boundary. Before cutover, exercise `chuck update --yes` both with and without a same-name
  directory present. Verify refusal and compare both legacy pointers and the shim. Run the
  supporting installer with the verified dummy archive and confirm it owns first activation.
  Use the stable shim for `--version`, `update --check`, `update --yes` and `update --rollback`
  after downgrading. Verify the predecessor's version for ordinary commands and the capable
  writer's identity for mutations. Exercise return to an intact retained target, then refuse
  altered retained bytes and conflicting same-version reuse on both the update and installer
  paths. Include a same-version archive with different recorded identity and an altered directory
  with the original archive. Refusal preserves the writer identity too. A verified reuse is
  idempotent. In disposable copies interrupt at
  shim cutover, before the `current` commit, after `current` selects the predecessor while
  `previous` still selects it, and after both pointer writes before intent removal. Observe the
  exact raw partial pair, then retry through the stable command and independently through the
  supporting installer. Assert the settled pair and no second transition in the recovery
  invocation, including repeated recovery faults and a blocked contender. For installer recovery
  assert the outer shell returns a recovery-only status and neither claims installation nor starts
  the dashboard. Pause a dispatched writer across replacement and verify it refuses under lock.
  With the predecessor current, test changed or missing writer bytes and shim loss across cutover.
  Verify that changes to the old pair cannot change the effective pair once the cutover seed is
  sealed. Refuse unexpected raw pointers, malformed intent and altered legacy entrypoint bytes
  without guessing their origin or overwriting the intent. Derive expected paths and hashes
  from the prepared fixtures and read them directly from disk. Keep user state, provider
  sentinels and the running dashboard's physical root intact. No real provider or live install
  participates in this acceptance. With a newer database in the disposable home, confirm the
  tagged v0.29.0 dashboard refuses startup, rollback preserves the database and catalog, and the
  stable writer returns to the supporting release.
- **Process admission (FS-09.A67).** Observe exact executable, environment and attempted writes
  from the dummy process at Settings checks, `chuck auth` probe/login, model import, qualified
  usage, ACP and terminal starts. Check explicit native-update simulation and background child
  attempts, a conflicting updater value at every environment layer, sparse PATH, Installed
  overrides and updater settings, and fake sign-in sentinels. Exercise Resume, both Switch
  directions and exact source rollback. Cover ordinary lifecycle effects through existing
  fixtures, including archive/Stop/Resume, composed inputs, PTY drain, recipient exclusions, turn
  boundaries, reconciliation, hooks and teardown (INV §6).
