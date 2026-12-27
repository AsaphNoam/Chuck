# Use installed provider CLIs only

**State:** Waiting to start

**Why:** The operator's users already install their CLIs. Remove duplicate downloads and
distribution work, including Antigravity. No former Bundle migration or setup wizard.

**Relevant requirements:** [FS-09.R102–R105 and A70–A72](../specs/features/FS-09-backends.md#installed-clis-only),
[FS-10.R41 and A25](../specs/features/FS-10-macos-installation.md#installed-provider-packaging),
[TS-04.R148–R149](../specs/tech/TS-04-integration-protocols.md#installed-provider-execution),
[TS-06.R49–R51](../specs/tech/TS-06-build-test.md#provider-free-release-archives),
FS-04.R62–R64/A42, TS-06.R39, INV §§1–3, 5–6, 8–12, 14–15, 17, 19–20, 22–24.

## Outcome

Open Chuck without a provider, install one independently and start a chat. Existing installed
users retain their settings. Older CLIs get precise repair guidance and usable features stay
available. No provider installer, optional download service, global Node prerequisite or CLI pin.

## Included work

- Remove provider binaries, transitive copies, dedicated launchers, source selection, API
  fields and bundle-only release checks. Keep adapter patches, SDKs and private Node.
- Cover first chat, onboarding, Settings → Backends, New Agent, desktop and phone errors,
  auth and update commands, automation and supported terminal paths. Update README, setup and
  release instructions. Replace bundle-only tests and retire superseded clauses on delivery.
- Check the adapters against TS-04.R149 at the implementation revision. Preserve permissions,
  session identity, input and cancellation. Keep installed Antigravity qualification separate.
  No cleanup of historical installations, database migration or publishing.

## State and ownership

| State and event | Next state and owner | Observable result |
|---|---|---|
| Old writer rejects smaller archive | Existing selection remains with old writer | Use the new installer once |
| Installer finds pending intent | Existing transaction recovers under install lock | Report effective pair, exit 4, explicit retry |
| Verification fails or staging stops before publication | Existing pair remains authoritative | No activation, retry or repair as directed |
| Candidate verified and selected | Stable writer owns current and previous under R39 | New commands use selected release, running dashboard unchanged |
| Interrupted publication or restart | Verified writer recovers recorded intent under lock | Report recovered pair or refuse uncertain state |
| Application rollback then forward update | New writer retains ownership across both transitions | Application changes independently of user CLIs and database |
| Provider missing or incompatible on start or resume | Existing session owner retains history and input | Action fails with repair guidance, no replacement session |
| Optional action refused or times out | Live session retains existing action settlement rules | Only confirmed lack of support suppresses the action |
| Stop, replacement or late response | Existing lifecycle owner invalidates prior session evidence | Stale callbacks cannot disable actions on replacement |

## How we will know it works

Run FS-09.A70–A72 in browser, CLI, API and provider fixtures, including old and unknown CLIs,
static capability contradictions and an updated launcher. Verify FS-10.A25 on Mac and both
Ubuntu targets with isolated packaged roots, interrupted upgrade, rollback and forward recovery.
Compare archive inventories and sizes with the preceding release. Record current signed-in
receipts or outstanding rows in [acceptance gates](../features/ACCEPTANCE-GATES.md).
