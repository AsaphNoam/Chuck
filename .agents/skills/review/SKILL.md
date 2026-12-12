---
name: review
description: "Explicit invocation only. Review one substantive change on explicit `/review`."
---

# Review work

`$ARGUMENTS` may name the unit or commit range.

Review another agent's substantive change. Use the named range or an eligible review unit from the handoff. Read its requirements before the diff. Check both directions: promised behavior actually works, and shipped user-visible behavior and architecture are specified. Verify normal-use defects and unnecessary parallel mechanisms at the relevant boundary. Tag findings with matching invariant classes. Challenge materially changed tests against TS-06.R35 and INV §17. Material visual changes require independent [rendered inspection](../design/SKILL.md#inspect-the-rendered-result).

## Close the review

Record findings using [finding and fix routing](../../../docs/features/FINDINGS.md).

If clean, close this unit and commit its review state. If **all** repairs are trivial/easy, perform [/fix](../fix/SKILL.md) in-session and close with verified fixes and handoff in one commit; name the findings and checks there. Otherwise record the **whole unit** in live **Review findings** for `/fix`. Commit only the handoff and leave product code and specs untouched. If prior repairs and current failures share an unresolved ownership or invariant problem, attach an inventory finding with the common cause.
