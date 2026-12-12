# Handoff and commits

## Keep the handoff useful

At each verified slice and before an intentional interruption, record the selected unit, completed work, next action, and checks passed or owed. On resumption check that state and the current diff before repeating work. Queue entries name the unit, commit or range, requirements and outstanding decisions. Git retains history. Remove resolved state and keep outstanding acceptance checks in [ACCEPTANCE-GATES.md](ACCEPTANCE-GATES.md).

A failed acceptance or provider check belongs in live **Review findings** under [finding and fix routing](FINDINGS.md). Reconcile every Must fix in a run report before archiving. If a conflicting writer or separate workspace prevents recording it on main, identify where the evidence is and what remains blocked. An archived report alone cannot put a finding in the fix queue.

## Commit and resume safely

Commit each verified slice directly on `main`, including its scoped state and applicable checks. Stage only owned changes. State-only roles commit the handoff and artifacts permitted by their role. An empty queue takes no commit.

Continue until the selected unit is complete, the user redirects, or an actual blocker or usage limit intervenes. Keep unfinished edits and leave the handoff resumable; list unverified work explicitly.
