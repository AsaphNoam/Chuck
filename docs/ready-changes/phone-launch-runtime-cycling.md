# Cycle runtime choices in the phone New agent modal

**State:** Waiting to start
**Why:** The operator requested direct runtime selection when launching an agent on mobile and approved a Fast mode toggle alongside the cycling controls.
**Relevant requirements:** FS-20.R61–R62, TS-08.R181, TS-13.R23, INV §13

## Outcome

In phone New agent, the operator can see the default runtime, cycle Backend, Model, and Effort, and
toggle Fast mode where supported without opening Advanced.

## Included work

Update the shared phone launch form used from projects and annotation assignments. Reuse the phone
runtime catalog and existing launch request. Backend and model changes reset dependent values, and a
refused launch retains the choices for correction. Scope the presentation change to phone launch.

## How we will know it works

Run [FS-20.A33](../specs/features/FS-20-mobile-remote-control.md) with focused phone form tests and a
rendered phone-width browser journey. Cover defaults, wraparound, dependent resets, supported and
unsupported capabilities, launch submission and refusal, and both launch entry points.
