---
name: architectural-review
description: "Review combined reliability before release or on explicit `/architectural-review`."
---

# Review architecture for a reliable development hub

`$ARGUMENTS` may narrow an explicit audit.

Use a fresh reviewer on the stable committed candidate after release preparation, including fixes-only releases. An explicit narrower audit can contribute bounded evidence; release completion requires combined-system coverage. Start from the previous release, its assessed capability/owner map and valid evidence, or the [core audit map](../../../docs/features/CORE-RELIABILITY-AUDIT-PLAN.md) for the first run. Read relevant requirements and pinned runtime facts.

Assess recoverable work, faithful delivery, progress, intended execution/workspace, truthful results and control, and operating cost. For each high-consequence scenario identify the real stimulus, promised response, owner and evidence. Trace changed assumptions through unchanged callers, schedulers, repair paths and installed artifacts. Probe consequential uncertainty; measure performance claims under representative workloads and distinguish local, fake and provider evidence.

Apply [finding and fix routing](../../../docs/features/FINDINGS.md) to live findings. Preserve existing owners; group new cross-system findings as one repair unit. Commit only the handoff, receipt and necessary bounded evidence. Reference every release-blocking finding in the receipt. A completed review can have open findings; `/fix` closes the repairs in that same receipt.

Create or update the [receipt and release gate](../../../docs/features/ARCHITECTURAL-RECEIPT.md) record for the candidate.
