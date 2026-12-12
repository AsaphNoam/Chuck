---
name: design
description: "On `/design` or automatically for material visual decisions in Chuck UI, including redesign, layout, motion and critique."
---

# Design UI

Use the active surface or the one specified in `$ARGUMENTS`.

`/design` runs explicitly or accompanies material visual work: new screens, redesigns, meaningful
composition/styling, motion, polish, or critique. Data wiring, behavior tests, copy-only edits, and
style-preserving fixes do not trigger it. It adds judgment to authorized work; it never selects or
enlarges a change. Standalone critique edits no repository files. Implementation follows the parent role and [AGENTS.md](../../../AGENTS.md).

## Ground the direction

Read the affected FS/TS requirement IDs, relevant FS-12/TS-08 rules, `ui/AGENTS.md`, affected code,
and one rendered incumbent surface. Inherit the shipped visual language unless redesign is requested.

For a narrow extension, state the intended improvement and important states briefly in the working
plan. For a new screen or redesign, also capture the operator's task, reading order, density, focal
point, product-specific hierarchy, motion purpose, and commitments to preserve. Explore two or three
compositions only when materially different structures remain open. Keep direction in the existing
plan; durable behavior belongs in FS and presentation architecture in TS-08. Critique uses the
requirements and incumbent as its direction without creating a document.

## Compose before decorating

Use real content ranges, including long names, dense work, errors, and empty states. Hierarchy should
express sequence, ownership, state, urgency, dependency, or scope. Keep frequent controls and
technical content clear; typography, spacing, alignment, and copy carry most of the finish.

Extend TS-08's tokens, primitives, feature composition, and presentation hooks. Preserve Core and
the declared skins. Do not introduce a framework, theme provider, dependency, token system, or
screenshot baseline merely to carry out this workflow.

## Make motion earn its place

Use motion for feedback, spatial continuity, or state comprehension. Frequent and keyboard-driven
actions normally stay instant. Prefer narrow CSS transform/opacity transitions; routine motion is
usually 100–250ms and under 300ms unless the interaction warrants more.

Preserve reading position, make repeated input interruptible, gate hover to capable pointers, and
provide reduced motion. Lifecycle animation belongs to newly observed transitions, never initial
render, reload, refetch, or history replay.

## Inspect the rendered result

Material visual changes require the working tree's real UI in a browser; use
[`BROWSER-SETUP.md`](../../../docs/features/BROWSER-SETUP.md) for isolated setup. The deterministic matrix supports,
but does not replace, inspection of the affected product surface. Choose supported widths from
the affected requirements; include the desktop floor for layout changes and relevant skins when
shared presentation changes.

Check the affected content/state range, keyboard and focus flow, hover feedback, hierarchy,
contrast, clipping, overflow, and stacking. Observe motion at normal speed, repeated/interrupted
input, and reduced motion. Source or static fixtures alone cannot establish these claims.

Name evidence and user consequence. In implementation, repair material in-scope findings and
re-render; stop when the direction and material issues are satisfied. Use independent rendered
critique for a substantial new/redesigned surface when it adds value, not automatically for local
edits. A review records findings using [finding and fix routing](../../../docs/features/FINDINGS.md); standalone critique reports in conversation only.
If the browser cannot run, leave the visual claim unverified.
