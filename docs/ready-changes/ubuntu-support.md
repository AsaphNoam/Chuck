# Ship Chuck on Ubuntu LTS

**State:** In progress

**Why:** The operator approved Ubuntu 24.04 and 26.04 LTS, desktop and headless, on
both x64 and ARM64. Users should be able to install and run Chuck without building it.

**Relevant requirements:** [FS-10.R30–R33 and A17–A19](../specs/features/FS-10-macos-installation.md#ubuntu-release),
[TS-06.R40–R44](../specs/tech/TS-06-build-test.md#ubuntu-release-targets), TS-06.R30–R31/R39,
TS-05.R12/R23, TS-03.R26/R94, FS-04.R42, FS-07.R20, INV §§2, 4–6, 8–10, 12, 14–15, 17, 20, 22–24.

## Outcome

One documented install command selects the right archive. Users can start a local dashboard,
configure installed Claude and Codex, run agents, update explicitly and roll back.
FS-10.R41 and TS-06.R51 replace bundle-specific release checks on both CPUs.
A headless host prints connection guidance without opening a public listener.

## Included work

Extend the existing release target resolution, assembly, bootstrap, stable updater, provider
resolution and release workflow. Preserve Mac compatibility. Adapt project path entry, desktop
capabilities, host wording and operator documentation. Keep existing Linux terminal support.
Exclude Windows, WSL certification, other distributions, distro packages, native desktop
integrations and bundled Antigravity. Publishing a release remains separate.

## State and ownership

Reuse TS-06.R39. The stable writer owns the selected pair independently of the dashboard.
The verified bootstrap handles initial provisioning and writer repair under the same lock.

| Event | Next state and durable owner | Operator sees |
| --- | --- | --- |
| Unsupported host, missing asset, wrong identity, lock contention or pre-commit cancellation | Existing selection or no install remains. Only the lock holder may clean up its stage. | Specific failure and retry guidance. |
| Fresh install, update or reinstall | Verified writer commits current and settles previous. Same-version reuse preserves the pair. | Effective version and command. Live agents stay on their original runtime. |
| Dashboard or browser fails after activation | Writer selection stays installed. Dashboard owns its running state independently. | Start retry and log path, or loopback URL and SSH guidance if running. |
| Explicit rollback | Writer selects the verified predecessor. Absent or invalid predecessor leaves the pair unchanged. | Effective version or refusal. Data stays in place even if the older app cannot read it. |
| Interrupted publication or lost result | Check reads without mutation. Under the lock, recovery settles the old pair before commit or the proposed pair after commit. Unverifiable state remains held for repair. | Effective pair or repair instructions. Recovery cannot repeat the requested transition. |
| Writer replacement, repair or restart | R39 keeps a complete verified writer independent of rollback. Restart selects the committed runtime. | Missing writer directs the operator to the matching installer. Recovery alone never reports a fresh install. |

## How we will know it works

Run the [completion checks](../features/CHECKS.md) and TS-06.R44 matrix. Record the
installed artifact identities, FS-10.A17 clean desktop and SSH sessions, A18 rendered
and provider journeys, A19 transaction failure controls and Mac regressions. Track
authorized live-provider evidence separately from automated checks.
