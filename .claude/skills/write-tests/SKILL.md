---
name: write-tests
description: "Author meaningful tests on `/write-tests`; automatically accompanies behavior changes needing new evidence or material test/fixture edits."
---

# Write purposeful tests

Use the selected parent scope or the explicitly requested test.

Within work or fix, reuse the parent scope, evidence and closure. Standalone `/write-tests` covers only the requested behavior and follows [completion checks](../../../docs/features/CHECKS.md). Read **R35 and its evidence table** in [TS-06](../../../docs/specs/tech/TS-06-build-test.md) and the [independent-oracle rule](../../../docs/features/INVARIANTS.md#17-tests-must-prove-their-contract-independently). Use the smallest check that distinguishes the plausible defect at the promised boundary. Reuse adequate coverage. For regressions, demonstrate pre-fix failure when practical. Isolate user data; credentialed provider runs need their own authorization.
