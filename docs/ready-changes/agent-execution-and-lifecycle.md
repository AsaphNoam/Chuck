# Agent execution and lifecycle

**State:** In progress
Fixture isolation, opener, archive, checkout and lifecycle claim checkpoints have been reviewed.
R61–R64 review closed with EXEC-RETIRE-1 in `f654e5b8`. TURN-TRIAL repairs are closed
and provider integration released the shared opener slot. See the
[handoff](../features/HANDOFF.md#active-change) for the review ranges and checks.
R56 caller migration review closed cleanly through `5a2014e0`. The signed-in provider and driver
[acceptance gates](../features/ACCEPTANCE-GATES.md) remain.
**Why:** New launch and wake paths should inherit the existing execution safety guarantees.
**Relevant requirements:** [TS-01.R56–R64](../specs/tech/TS-01-architecture.md#session-opening-and-agent-lifecycle),
TS-06.R48, TS-02.R54, TS-02.R69, TS-04.R95, TS-04.R127, TS-10.R48, TS-12.R15–R16.
INV §1–§6, §9, §12, §15, §17–§20, §23–§24.

## Outcome

Every caller uses the same execution safeguards without recreating launch, registration or
teardown. Preserve [FS-01](../specs/features/FS-01-agent-lifecycle.md) R1–R7, R10–R15,
R17–R29, R33–R36, R41–R45, R51, R53–R54, R61, R63–R64. Provider logic interprets evidence
(TS-04.R139–R145), application services own work policy (TS-01.R75–R84) and runtime owns
turn settlement (TS-01.R42–R45). Recheck their landed contracts before each
overlap. Keep the transport-loss draft independent. No schema, retention, wire or UI changes.

## Included work

Land independently verifiable slices. Retire each displaced path as its last caller moves.

1. Isolate runtime and server fixtures (TS-06.R48). In parallel, characterize each opening
   and lifecycle outcome below before moving it. Extend `TestServerLaunchSpecHasOneBuilder`
   and `TestDerivedEffectsAndBoundedPasses` across moved packages. Check import direction.
2. Share New, Load and Fork one operation at a time. Then separate publication and discard
   (R57–R58). Independently move archive, lifecycle and checkout claims (R59–R60).
3. After both, separate composition from registration (R61). Use one integration owner across
   opener, builder and registration. Serialize edits to startup and turn semantics.
4. Trial R62–R64 with the callers and barriers below. Keep caller orchestration over shared
   claimed operations if a common wake needs origin switches, leaks locks or moves a decision.
5. Migrate guarded Stop, resume/wake, launch, Switch, then Edit and rewind separately.
   Check recovery with each slice. The separate
   [package extraction](../specs/tech/TS-01-architecture.md#complete-the-server-package-extraction)
   owns the lifecycle package move under R56 and R85–R86.

## State and ownership

| State and event | Next state and durable authority | Observable result |
|---|---|---|
| Archive reserved during start, then cancelled | Reservation released, prior archive flag persists | Older start finishes, new starts can retry |
| Start or removal enters first | Winner holds path through release, running record or workspace removal record survives | Loser refuses promptly, restart checks durable users |
| Opening fails, times out or exits early | Claim unwinds to prior session or failed fresh cleanup under R58, R61 | No leaked access or duplicate agent, unresolved terminal cleanup retains Stop target |
| Fork publication uncertain or child exits | Fork attempt pending until reconciled or committed child owns history | No destructive retry on uncertainty, committed child remains discoverable |
| Wake denied or preparation fails | Work owner keeps its receipt and attempt rules | No prompt, spent mail opportunity stays spent, undelivered mail survives |
| Room moves during resume | Room attempt abandoned or skipped, running row remains | Idle agent, no stale prompt |
| Stopped mail activation fails after resume | Ordinary claimed Stop, mail owner retains undelivered content | On successful stop, no running agent, only matching schedule cancelled |
| Antigravity claim invalidated after resume | Quota owner retains current decision, discard only this generation | No prompt or notice, replacement schedule survives cancellation of original context |
| Attempt recorded, runtime refuses before sending | Task owner counts failed start unless already confirmed, admitted quota owner holds for attention | No invented prompt or turn end |
| Delivery times out after handoff | Existing input receipt owns uncertainty | No inferred delivery or automatic replay of uncertain input |
| Stop, Cancel or late exit | Running record and session follow FS-01.R6–R7 and R17–R21 for the proved execution | Cancel targets the turn, Stop ends the execution, stale callback cannot touch successor |
| Deferred release or room cleanup meets a newer private turn | Task or room owner retains its existing disposition, active turn keeps the runtime | No Stop or Cancel of the private turn even on the same generation |
| Switch target fails before cutover completes | Restore source snapshot and journal after safe stop, otherwise preserve cleanup evidence | Rollback or explicit failure, never two processes |
| Switch applied but marker append fails | Target identity, running record and access stay current | TS-03.R73 refresh error, no rollback |
| Edit interrupted in preparation before dispatching rewind or committing | Aborted edit retains original and recoverable draft | Stop leaves stopped, Cancel restores prior running or stopped state |
| Rewind sent, answer missing | Persisted rewind awaits native proof, Stop defers read-back to Resume | Cancel cannot withdraw it. Block conflicting use until proved cut or uncut |
| Edit committed, publication fails or Stop arrives | Edit decision and receipt retain revision, recovery finishes journal and releases unsent input | No duplicate submission, prior peer approval cannot stop revised execution |
| Shutdown during start or restart during transition | Drain within budget, recover by process proof, transition and domain records before readiness | Refuse new starts during drain, preserve uncertain orphans, no premature dispatch |

## How we will know it works

- Compare identical fixture groups under normal, race and shuffled runs per TS-06.R48.
  Use controlled failures from spawn through applied writes. Compare actual frames and argv,
  child/group liveness, registration access and files, registry visibility, SQLite rows,
  transcript and API before and after restart. Include deferred registration, concurrent rename,
  special publication, shutdown and failed readiness. Cover FS-01.A1–A5, A7–A13, A35–A36,
  FS-06.A3, FS-07.A3, A7–A8, FS-24.A1–A2. Retain existing signed-in and driver gates.
- Race both checkout orders, aliases, durable takeover, removal after restart, group contention,
  archive cancellation, peer Stop inheritance and follow-up completion against replacement.
  Extend `TestPipelineRunWorkspaceRemovalSeesEveryUser` and `TestGroupAndPeerStopReachPreparingEdit`.
  Exercise exact-turn cancellation and guarded Stop with a newer private turn and a restart
  orphan. Retain `TestPipelineStopRoomPreservesPrivateTurnOnSameGeneration`.
  Cover FS-02.A57, FS-05.A16–A17, FS-06.A31, FS-14.A57–A60, FS-19.A3–A4, A8, FS-23.R3.
- Trial stopped mail before checkout failure, running task refusal, room changes, quota admission
  in both lock orders and Switch rollback. Supersede the quota episode after resume before
  revalidation, cancel the request and deliver an old exit callback after replacement. Assert all three
  R63 outcomes, policy unlock before discard, claim release and surviving successor access.
  Compare domain commits, actual turns, frames and receipts. Cover FS-01.A9, A17–A18, A24–A27,
  A43, A45–A46, FS-06.A15, A23, FS-16.A16, FS-21.A35.
- Disconnect during Switch teardown and fail marker append after cutover. Verify the target's
  credentials and identity survive an applied switch. Race Stop and Cancel with preparation,
  sent rewind and committed Edit. Extend `TestRewindCancelCannotWithdraw` and
  `TestRewindStoppedReadsBackOnResume` through restart. Follow [completion checks](../features/CHECKS.md).
