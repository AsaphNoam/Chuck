---
name: design-feature
description: "Explicit invocation only. Develop an idea into confirmed specifications on explicit `/design-feature`."
---

# Design a feature

`$ARGUMENTS` may name an existing idea or describe a new one.

`/design-feature` turns one new or recorded idea into work that is ready to implement. It changes
specifications and planning documents, not product code.

Make the lightweight `/ux` trigger check in the [UX skill](../ux/SKILL.md) while shaping behavior. A full UX pass accompanies
this role only when the feature changes an established task flow or introduces an unfamiliar or
consequential decision, ambiguous state, recovery path, long-running operation, or AI uncertainty.
When it runs, apply its task framing before presenting the proposed behavior in step 4. Put durable
results into the planned FS requirements and acceptance items, not into a separate UX artifact. If
the trigger does not pass, continue without recording a UX ceremony or rationale.

1. Use the idea named by the user from any `docs/ideas.md` section, including `Known things to
   improve`. A new prompt can supply the idea directly. Clarify an ambiguous name.
   If none is named, automatic selection is limited to the available or resumable ideas: choose any
   resumable entry under `Ideas being defined` or available entry under `New ideas`; the explicit
   role invocation authorizes that selection. Idea age and other role queues do not constrain the
   choice. Ignore template examples. Ask for an idea if both queues are empty.
2. Move a newly selected idea to `Ideas being defined`, then work with the user to understand its
   outcome, scope, exclusions, edge cases, compatibility, and acceptance criteria.
3. Draft the feature specification first. Extend an existing FS when it already owns the capability;
   create a new one only for a distinct capability. Mark every unshipped requirement `(planned)`.
4. Explain the proposed feature behavior in the conversation before asking for confirmation: state
   what changes, when it happens, where its data lives, what users and agents/API clients observe,
   lifecycle/retention effects, exclusions, and each remaining product decision. Do not ask a
   person to confirm an unspecified “behavior.” Then wait for their confirmation before designing
   the architecture.
5. Draft the matching technical specification using the relevant code, pinned interfaces and
   invariants. Verify an assumed limitation before proposing a workaround. Apply [lifecycle
   design](#lifecycle-design) where relevant. Explain the options and wait for material unresolved
   decisions reserved by [AGENTS.md](../../../AGENTS.md#when-to-ask-the-user), including destructive migrations and
   externally visible protocol changes. Choose reversible implementation details within scope.

6. When both specifications are complete, create a descriptive file in `docs/ready-changes/` with
   the exact requirements and acceptance evidence, remove the source idea, and run the documentation
   checks. Do not make the change active in `HANDOFF.md`; implementation has not started. Commit the
   specifications, the ready change, the removed idea, and the state file together.

If a material decision remains unresolved, leave the idea under `Ideas being defined` and do not
call it ready. Keep partial specifications honest and record what is needed from the user.

## Lifecycle design

When durable state, waits, or effect ownership changes, record the affected transitions in the
change file. Use a state/event table for interacting transitions; give the next state, durable
owner, and observable result. Include only reachable events;
consider restart, Stop/cancel, owner replacement, failed input, quota/timeout, and late callbacks.
An unresolved reachable transition is an open question. When this exposes actual ownership or
recovery risk, have a fresh-context capable subagent review the planned items using [review-design](../review-design/SKILL.md) before
step 6. Revise within this design unit; retain only unresolved findings in the handoff. A local
state addition without such risk does not require an independent review.
