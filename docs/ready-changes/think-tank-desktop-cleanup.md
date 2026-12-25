# Think Tank desktop cleanup

**State:** Implemented, awaiting review

**Why:** The operator approved the compact right-sidebar design and the room, setup,
dialog and agent-tab changes on 2026-12-25.

**Relevant requirements:** [FS-12.R76–R77](../specs/features/FS-12-application-interface.md),
[FS-21.R64–R66](../specs/features/FS-21-think-tanks.md),
[TS-08.R194–R197](../specs/tech/TS-08-frontend-presentation.md),
[INV §§2, 3, 8, 10, 13](../features/INVARIANTS.md).

## Outcome

Follow a discussion while keeping the draft, delivery timing and speaker visible. Match
tinted bubbles to individual participant cards under Goal. Choose a workspace only when
looking up a file or command, and keep that workspace identifiable in the sent message even
when agents share a name. Keep private chat explicit.

## Included work

Room overview, discussion, openings and controls, searchable setup with pencil editing,
shared opt-in dialog sizing for setup, Files, Commands, Save and End, and compact agent
membership summaries. Preserve other dialog defaults, project cards, Archive, ended history,
phone UI and server behavior. The approved visual references are in the project's shared
`think-tank-study/Sidebar-tints.html` and `think-tank-study/Think-Tank.html` (setup,
dialogs and agent tab). The specifications govern the pencil, widths and interaction details.

## How we will know it works

- [FS-12.A46](../specs/features/FS-12-application-interface.md#5-acceptance-criteria)
  covers the working UI in all four appearances, desktop widths, constrained height, reader,
  focus, source errors and dialog recovery. Include a default-dialog regression check.
- [FS-21.A46–A48](../specs/features/FS-21-think-tanks.md#5-acceptance-criteria)
  cover shared delivery, workspace switching and stale replies, setup edits and template
  reuse, and membership navigation. Use focused component tests and the rendered fake-provider
  journey. Capture the actual UI for comparison with the approved mockups.
