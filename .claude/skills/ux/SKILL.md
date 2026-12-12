---
name: ux
description: "On `/ux` or automatically during design or implementation of a changed task flow, consequential decision, ambiguous state, recovery, long-running operation or AI uncertainty."
---

# Shape and test the experience

Use the operator task specified or implied by the request.

`/ux` runs explicitly or during feature design/implementation when an established flow changes or
there is an unfamiliar/consequential decision, ambiguous state, recovery, long operation, or AI
uncertainty. Ordinary familiar additions, internal wiring, styling, and specification-preserving
fixes do not trigger it. It does not select work or authorize implementation.

## Start with the human task

Read the relevant FS acceptance IDs and adjacent shipped experience. Frame the operator, entry
state, intended result, critical decisions, completion signal, and material consequence/recovery
branch. Default to Chuck's experienced internal operators: speed, density, keyboard flow,
predictability, and control. Do not invent novice needs or research evidence.

Walk the risky steps: can this operator find the action, and does feedback explain progress,
consequence, and next action? Name the likely failure before adding a control. Preserve work on
errors; disclose material scope, uncertainty, cost, and permissions; offer recovery when needed.
For CLI work, retain composability, meaningful exit status, concise help, and non-TTY behavior.
Add only mechanisms that resolve a concrete task risk.

## Harden behavior before the contract hardens

Use the frame before feature confirmation to resolve hidden prerequisites, unclear states, unsafe
consequences, and dead ends. Put durable behavior and task-based acceptance in FS; keep transient
reasoning in the plan/conversation. Confirm material assumptions about operator habits at the
existing human checkpoints; ask only for decisions those checkpoints reserve.

## Exercise the task in the real product

Validate in the real product when interaction, timing, state, recovery, or unresolved risk could
change the judgment; explicit standalone critique also requires this. Reuse
[`BROWSER-SETUP.md`](../../../docs/features/BROWSER-SETUP.md). Run the primary task and material branch, not a product
tour. Acceptance tests suffice for ordinary behavior outside these risks.

A finding states task/context, observed friction and evidence, consequence, and a proportionate
improvement. Static hypotheses remain risks, not experienced findings. In build/fix work, repair
in-scope findings under the normal specification rules and repeat the affected task. In review,
record findings using [finding and fix routing](../../../docs/features/FINDINGS.md). Standalone critique reports in conversation and edits no repository
files. If the real path cannot run, state what remains unverified. Stop once the scoped task,
state/consequence comprehension, and material recovery branch work.

## Work with `/design` without splitting the experience

UX owns task sequence, language, discoverability, state, consequence, and recovery; design makes
them perceptible through hierarchy, composition, typography, color, and motion. When both trigger,
share one task frame and rendered pass. Record each problem once; visual polish cannot replace a
missing step or recovery path. `/usability-review` owns broad acceptance-journey regression.
