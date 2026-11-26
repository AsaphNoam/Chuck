# Make desktop Tasks easier to scan

**State:** Waiting to start

**Why:** The operator asked for a more readable Tasks page and approved the interactive
single-column design on 2026-11-26.

**Relevant requirements:** FS-16.R62/A45, TS-08.R178, INV §1/§2/§8/§13.

## Outcome

Scan each project for work that needs attention, understand what a task is waiting for,
and open its recovery controls without losing the surrounding sequence.

## Included work

- Put the project picker beside the Tasks title and scope totals beneath it. Keep each
  project's heading, active groups, schedules, and collapsed completed history in that order.
- Use one shallow card for each existing related-work group or standalone task. Show task
  title on the left, status and disclosure on the right, and the current wait or attention
  reason immediately beneath its title. Give attention a restrained tint and accent edge.
  Use quiet separators and shallow indentation within groups.
- Open instructions, creator, full lineage, results and recovery inline. Keep the distinct
  descendant disclosure, boundary Reveal, stage and agent links, and existing authoring
  controls. The change is scoped to desktop presentation and uses existing task lifecycle,
  query, and action contracts.

## How we will know it works

Use [FS-16.R62](../specs/features/FS-16-dependent-work.md#27-desktop-tasks-reading-layout),
[FS-16.A45](../specs/features/FS-16-dependent-work.md#5-acceptance-criteria), and
[TS-08.R178](../specs/tech/TS-08-frontend-presentation.md). The preview used sample data
and passed Chromium checks for keyboard disclosure, project filtering, descendant collapse,
history, and dense light and dark layouts. Implementation acceptance requires the real Tasks
route at 1024px and wider in all built-in appearances, plus the applicable FS-16.A27–A32
and A39–A41 behavior checks.
