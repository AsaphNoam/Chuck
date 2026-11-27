# Skill autocomplete on phone and inline skill names on desktop and phone

**State:** Waiting to start
**Why:** The operator requested a phone skill picker, approved its read-only metadata access, and
requested blue picked names on both surfaces and skill-only suggestions wherever supported.
**Relevant requirements:** FS-20.R57–R58/A29–A30, FS-03.R33/R121–R122/A96,
TS-08.R176–R177/R180, TS-13.R32, TS-03.R24/R95, TS-04.R24,
INV §1/§2/§8/§10/§11/§13/§14/§16/§17/§23.

## Outcome

In a running phone chat, type `/`, `#`, `$`, or `@` to find a skill. On desktop and phone, a
picked result shows its name in blue in the draft and sends the original invocation.

## Included work

- Reuse the existing command matching and invocation formatting. Codex's composer list contains
  its advertised `$` skills. Claude's contains its advertised skills and commands. Desktop `@`
  still offers file results. Keep results scoped to the current chat, runtime and token.
- Admit the existing command-list GET on the authenticated paired-phone API. The approved
  response contains names, descriptions and optional input hints. Apply the opt-in composer
  projection on both listeners. Workspace search stays out of scope. Render labels in the open
  draft and keep the original invocation in browser-local storage and delivery.
- Provider evidence from the release-locked packages: Codex ACP 2.1.1 `buildAvailableCommands`
  reads the native skill list and prefixes skill names with `$`; Claude ACP 0.85.1
  `getAvailableSlashCommands` serializes one list as name, description and optional hint, with no
  skill discriminator. Both package tarballs matched `scripts/release/package-lock.json`.

## How we will know it works

- Exercise FS-20.A29–A30 for all prefixes, a nonempty draft with an attachment, dismissal,
  unavailable and stale results, and normal Send or Steer. Verify phone-width rendering and
  the paired iPhone and Android tap, scroll and software-keyboard journey.
- Exercise FS-03.A96 for Codex skill-only and Claude combined results, blue draft labels,
  editing, undo/redo, restoring saved text, and exact delivered invocations.
- Exercise TS-03.R95 and TS-13.R32 through the HTTP boundary. Verify the unqualified GET,
  remote route inventory and workspace-search denial.
