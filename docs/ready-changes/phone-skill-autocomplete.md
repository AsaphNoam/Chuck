# Skill autocomplete in the phone composer

**State:** Waiting to start
**Why:** The operator requested a mobile skill popup triggered by `/`, `#`, `$`, and `@`,
and approved read-only access to the agent's advertised command metadata on paired devices.
**Relevant requirements:** FS-20.R57–R58/A29–A30, FS-03.R33, TS-08.R176–R177,
TS-13.R32, TS-03.R24, TS-04.R24, INV §1/§2/§8/§10/§11/§13/§14/§16/§17/§23.

## Outcome

In a running phone chat, type any supported prefix, filter that agent's advertised list, and
tap a command to insert it into the draft. Keep typing or send it through the existing composer.

## Included work

- Reuse the existing command matching and invocation formatting. Each prefix offers only skills
  and commands. Keep the popup and its results scoped to the current chat, runtime and token.
- Admit the existing command-list GET on the authenticated paired-phone API. The approved
  response contains names, descriptions and optional input hints. Workspace search stays out
  of scope. Selection writes draft text through the existing composer path.

## How we will know it works

- Exercise FS-20.A29–A30 for all prefixes, a nonempty draft with an attachment, dismissal,
  unavailable and stale results, and normal Send or Steer. Verify phone-width rendering and
  the paired iPhone and Android tap, scroll and software-keyboard journey.
- Exercise TS-13.R32 through the remote HTTP chain and verify the route inventory and
  workspace-search denial.
