---
name: review-design
description: "Explicit invocation only. Review a waiting change on explicit `/review-design`."
---

# Review a design

`$ARGUMENTS` may name a waiting design.

`/review-design` independently checks another author's waiting change and its cited planned FS/TS items before implementation.
Use the named change, or choose one waiting change when none is named. Read the cited
requirements, adjacent shipped contract, and matching invariant classes. Change no product code,
specifications, or change file.

Check three things:
- **Scope:** each requirement serves the confirmed outcome, a real report, or a binding invariant.
  Unneeded modes, abstraction, and hypothetical edge-case machinery are findings.
- **Extension:** reuse an existing capability, seam, route, or storage shape where it fits. A new
  mechanism must justify its contract and maintenance cost.
- **Evidence:** verify claimed capabilities and limitations against the actual code and pinned
  tool. Research newer releases or alternatives when a claimed limitation drives a workaround.
  Check existing guards before claiming a failure.

For lifecycle designs (see [lifecycle design](../design-feature/SKILL.md#lifecycle-design)), inspect each reachable transition for state, owner, observable result,
failure, concurrency, and recovery. Also check planned tags, consistency with shipped requirements,
observable acceptance, and reserved human decisions.

Every finding states who encounters what consequence and when, with supporting evidence. Record
real findings in the handoff's **Review findings** using [finding and fix routing](../../../docs/features/FINDINGS.md); page-only defects belong in **Design
consistency notes** and do not block implementation. Open Must-fix design findings block starting
that change. A round without user-visible or unbuildable consequences closes the review; do not
request another pass for proofreading. Commit the review state and report the outcome.
