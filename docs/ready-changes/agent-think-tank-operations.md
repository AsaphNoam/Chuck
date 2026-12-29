# Operate Think Tanks and templates from agent chat

**State:** Implementation review closed. Storage and agent-access reviews are
closed through `a3b79d14`. Controls, judge repair, queued shared messages,
annotations and desktop attribution landed at `83dcaea9`. THINK-TANK-CONTROLS
closed at `397309a2` after the independent fix check and full local verification.
Credentialed Claude and Codex acceptance remains in
[Acceptance gates](../features/ACCEPTANCE-GATES.md).
**Why:** The operator wants agents to carry out the same room work as humans without
using the operator CLI. Confirmed 2026-12-28.
**Relevant requirements:** [FS-21.R67–R73 and A49–A52](../specs/features/FS-21-think-tanks.md#agent-created-think-tanks),
FS-17.R23/A14, FS-18.R24/A20, [TS-14.R34–R40](../specs/tech/TS-14-think-tank-control-plane.md#agent-supervision),
TS-05.R32, TS-04.R84, TS-01.R79/R87 and INV §§2–6, 8–11, 14–18, 20–24.

## Outcome

Agents can discover, start, inspect and manage rooms across projects, including nested
rooms and one shared template library. Interventions retain the real actor. Members
cannot bypass the floor or raise their own limit. Deletion requires acknowledgement.

## Included work

1. Share admission and projection with the existing room operations. Land migration,
   actor propagation and replay tests before exposing writes. Coordinate with the
   room package move wherever it stands. No dependency on finishing that extraction.
2. Expose discovery, templates, creation, inspection and exact published synthesis.
   Include existing chats, goal attachments, independent openings and judge repair.
3. Expose controls, messages and annotations. Complete dashboard attribution, tool
   contracts, redaction and installed guidance. Keep the existing turn protocol, remote
   deny list, provider permissions and pipeline ownership.

## State and ownership

| State and event | Next state and durable owner | Observable result |
|---|---|---|
| Invalid setup, stale generation or failed staging before commit | No command accepted. Stager releases unowned copies. | Refusal identifies the repair. No launch. |
| First save or create wins | SQLite stores the snapshot or setup with reserved IDs and receipt. Room service progresses setup after commit. | Saved template or room ID and current phase. |
| Lost response, concurrent retry or creator replacement | Same durable caller and intent recover one result. New intent conflicts. Old generation cannot commit. | No duplicate launches, input, saves or controls. |
| Creator stops, child room starts or a selected chat is busy | Room remains independent. Ordinary scheduler waits for eligibility. | No preemption or implicit wait by the caller. |
| Setup fails, quota interrupts, restart or pipeline Stop | TS-14.R2/R6/R14/R19–R23 recovery or closure owns reserved slots and attempts. | Completed work retained. Retry targets the failed slot. Stale callbacks cannot publish. |
| Message during a turn or openings | Room holds attributed input through the boundary. End retains undisclosed input per FS-21.R37. | Queued then published or marked undiscussed. No hidden opening exposed. |
| New annotation recipient launches but delivery fails | Room receipt retains identity. Recovery reconciles an interrupted launch. History, mail and wake commit together on valid retry. | Show target and delivery state. No second launch. An uncertain target needs inspection. |
| Control races membership, revision, or closure | Room transaction applies only a valid transition. | Refusal or one attributed result. No self-increase or extra contribution. |
| End, judge success or failure | Room retains history. Judge release follows ordinary finalization or explicit retry. | Only finalized synthesis is readable as a result. |
| Delete while pinned, busy, stale or unacknowledged | Room unchanged. | Explain the blocking condition. |
| Eligible deletion and later replay | Commit removal with exact blob cleanup, then drain even across restart. Retain spent creation key digest, templates and independent chats. | Gone on replay. No recreation. |

## How we will know it works

Exercise FS-21.A49–A52 and repeat A24–A27, the turn-tool assertions from A28, A35, A39 and A43–A45. Include legacy
rows, concurrent human and agent controls, injected commit failures and late generations.
Verify registered tool outcomes (FS-17.A14), installed knowledge (FS-18.A20), and
attribution in the built desktop. Run affected race tests and normal Go, UI, embed and
documentation checks. Preserve credentialed provider acceptance evidence or record
what remains outstanding.
