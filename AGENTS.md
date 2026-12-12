# AGENTS.md — Chuck

Chuck is a local Go server with an embedded React/Vite UI that supervises agent CLIs.

## Repository work

Each provider’s `SKILL.md` owns its role. Follow the selected skill and open references only as needed. `/work`, `/review`, `/fix`, `/design-feature`, `/review-design`, `/usability-review`, `/investigate-bug` and `/release` require explicit invocation. Design, UX and test companions support authorized work; architectural review also runs before release. Outside an explicit role request, work only on what the human asked for.

Feature and technical specs define the product. Read the [spec authoring rules](docs/specs/README.md) when changing requirements. Ideas and archives supply context.

## Start with the current state

1. Use the injected handoff header, or read **Current position** and **Active change** in [HANDOFF.md](docs/features/HANDOFF.md). Open the selected queue and change by name. For edits, inspect Git status, staged changes and the existing diff in affected paths. Preserve other people's work.
2. Use the unit the human names. For a queue-owning role, an explicit command with no unit selects one eligible unit from its own queue. Say which one. Other queues and chronology do not gate it. Companions inherit the active task. For a standalone critique or test with no identifiable scope, ask which surface or behavior to examine.
3. Read the governing FS/TS items and any invariant classes cited by the unit or implicated by the changed boundary. A familiar, local edit with no affected invariant can proceed directly. For independent review, unfamiliar behavior or changes spanning subsystems, scan the [trigger index](docs/features/INVARIANTS.md#trigger-index) for additional classes and read the matching bodies. Apply INV §6 when a runtime, driver or external execution interface participates in the agent lifecycle.
4. Keep one originating unit through review and repair. Administrative commits, including fix closure, handoff edits and release records, never create review units. Companions reuse the parent’s scope and already-loaded context.

## Working rules

- Use the native patch/edit tool for source.
- Edit UI source in `ui/src`. Generate `internal/server/ui/dist` with `make embed`; keep the server loopback-only.
- Keep matching skills in `.agents/skills` and `.claude/skills` identical.
- Before substantial exploration, assess whether focused delegation saves time, cost or context. Give independent agents bounded ownership, necessary evidence and verification criteria; integrate their results. Keep tightly coupled decisions together. Use the [model routing table](docs/features/MODEL-ROUTING.md) when choosing a model.

Answer directly. Prefer the simplest maintainable change. Propose valuable out-of-scope refactors separately with their cost and benefit before implementation.

## When to ask the user

Ask when an unresolved product, security, privacy, retention or compatibility choice changes the contract, an action needs credentials or destructive/irreversible authority, requirements conflict, or required checks remain blocked after reasonable attempts. Record a blocking decision and its consequence in **Blocked on human**. Make reversible local choices within the contract; flag consequential assumptions for review. A local note cannot narrow a promised requirement.

## Finish the work

For changes, follow the [completion checks](docs/features/CHECKS.md) and [handoff and commit rules](docs/features/CHANGE-STATE.md). Push only with authorization covering what will be published.

Tell the operator the outcome, any material risk or verification limit, and the next action and owner when one remains. Include a fix routing recommendation when another agent needs to take the unit.
