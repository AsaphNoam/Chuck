---
name: investigate-bug
description: "Explicit invocation only. Diagnose a reported failure on explicit `/investigate-bug`."
---

# Investigate a reported bug

`$ARGUMENTS` supplies the symptom, log excerpt or path.

Capture the report as given, its entry point, environment, version and logs or absence of logs. Ask for a report if none was supplied. Read the requirements governing the symptom and check history for a repair since the reported revision. If it works as specified, explain the mismatch and route a requested improvement to the ideas list. Record a requirement gap separately from any code defect.

Trace the evidence that distinguishes plausible causes. Try the reported path and environment where available. Label conclusions **confirmed**, **probable** or **undetermined**. Distinguish reproducing a defect from establishing that it caused this incident. If missing diagnostics prevent attribution, record the missing observation and question it would answer.

Keep product and spec files read-only. A reproducible failure may be committed as a skipped regression referencing its finding. Use [finding and fix routing](../../../docs/features/FINDINGS.md) for one investigation unit plus confidence labels. Commit the handoff and any skipped reproduction.
