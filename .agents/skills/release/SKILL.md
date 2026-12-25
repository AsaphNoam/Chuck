---
name: release
description: "Explicit invocation only. Prepare a Chuck version on explicit `/release`."
---

# Cut a release

`$ARGUMENTS` may supply the intended version.

1. On clean `main`, identify the highest merged release tag and the commits since it. Read the live review queue, findings, human blockers and [owed gates](../../../docs/features/ACCEPTANCE-GATES.md). Report open units for a human decision; send open Must fix findings to `/fix`. Read the relevant release requirements in FS-10 and TS-06.R13–R22.
2. Compare agent-facing changes in the range with the embedded `internal/agentknowledge/operating-chuck/` package. Update affected guidance under FS-18 and TS-11.R1/R8, README install/command claims and release component pins where needed. Record when the range changes nothing agent-facing. Keep product fixes in their own unit.
3. Use the version the human specified, or propose patch for fixes/internal changes and minor for new/changed capability. Obtain version confirmation before tagging. Every release candidate requires passing `make test` and `cd ui && npm test` results (TS-06.R5). Reuse results that meet the [completion checks](../../../docs/features/CHECKS.md) criteria and run each suite whose evidence is missing or invalidated. Then run `make dist VERSION=<version>`. Hosted CI assembles the Darwin archive and private Node runtime.
4. Commit verified preparation. Obtain or reuse the candidate's [architectural review](../architectural-review/SKILL.md), then run the [receipt and release gate](../../../docs/features/ARCHITECTURAL-RECEIPT.md) before tagging. Recheck after any candidate change.
5. Create an annotated `vX.Y.Z` tag with message `Release vX.Y.Z`. Report the branch, count of all unpushed commits and tag. Pushing main and the tag triggers publication and requires explicit authorization for that scope. Without it, stop at the local tag.
6. After authorized publication, verify release CI, archive, checksum, manifest and installation evidence. If the run failed, read its summary or run `node scripts/release-diagnostics.mjs <run-id> [attempt]`, which also explains jobs that have no log. Distinguish failed, waived or owed native/provider/device checks from passes. Record failures in the [handoff](../../../docs/features/CHANGE-STATE.md).
7. Record actual release state and owed gates, archive settled handoff content under `docs/archive/state/HANDOFF-through-YYYY-MM-DD.md`, and keep the injected header under 8 KiB. Commit the scoped state and report what the version delivers and what remains unverified.
