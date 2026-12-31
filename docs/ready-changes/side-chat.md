# Side Chat

**State:** In progress
**Why:** Operator approval of persistent, full-capability side chats on 2026-12-30.
**Relevant requirements:** [FS-25](../specs/features/FS-25-side-chat.md) R1–R4, R8–R18
and [TS-17](../specs/tech/TS-17-side-chat.md) R1–R14. INV §§1–11, 13–24.

## Outcome

Ask about an agent or pursue independent work while it runs. Follow its progress on demand,
then promote the same conversation into its project group when needed.

## Included work

Desktop and paired phone, ordinary persistent launch, automatic transcript fallback,
scoped context delivery, linked visibility, annotation, promotion and retention.
No background summaries, recap checkpoint, new provider protocol or automatic intervention.

## Implementation checkpoints

1. Add SQLite reservation storage, collision protection and offline reindex exclusion.
2. Connect preflight, reservation, exact command replay, recoverable first input and
   atomic publication to persistent launch.
   Qualify the packaged native cut per provider. Fall back to the transcript
   wherever persistent New is supported.
3. Implement parent evidence selection and delivery, and Follow Parent.
4. Wire desktop and paired-phone journeys, annotation targeting, promotion, group and
   archive ordering. Run integration, rendered and signed-in acceptance.

## State and ownership

| State and event | Next state and durable owner | Observable result |
|---|---|---|
| New, preflight refusal or cancel | No session or accepted receipt | Editable draft and specific reason |
| Native fork provably refused | Same reservation and first input start from the transcript | One side chat, no notice |
| Accepted, allocation starts | Creation command reserves child and owns first input | Pending with same-command lookup |
| Allocating, Stop, timeout or restart | Launch owner reconciles exact attempt, proven unsent recoverable or uncertain held | Retry safe work or explicitly dismiss uncertainty under TS-17.R4 |
| Publication succeeds, first send fails | Linked session persists, one input receipt owns recovery | Reopen same child, no duplicate |
| Linked, parent progresses or changes provider | Same link and previous coverage | Newer evidence available without waking |
| Linked, child claims eligible turn | Turn holds bounded range under link version | Evidence time and gaps, pending coverage |
| Turn succeeds | Matching settlement advances coverage only for supplied input | Answer in timeline |
| Preparation fails or input refused | Accepted owner retains recovery, refusal leaves state unchanged | Retry, disable following or recover input |
| Stop, cancel, quota or interrupted write | Session persists, receipt/activation records known result or uncertainty, quota owns held work | Resume or reconcile, no blind resend |
| Restart or owner replacement | Rehydrate membership, settled ranges and receipts, suspend unsupported continuity | Show last reliable point and next action |
| Follow off, parent rewound or evidence lost | Link retains point, automatic updates disabled or suspended | Explicit resume, accept revision or remain off |
| Resume following | Link enabled, catch up on next eligible turn | No immediate inference |
| Terminal switch while linked | Session claim refuses before Stop | Promote affected children first |
| Offline reindex or Edit | Links survive session projection rebuild | Only published children visible |
| Promotion races a send or move | Commit independence in current group under claims | Same timeline, earlier claimed turn may finish |
| Old callback arrives | Only exact surviving owner may settle its operation | No relink, replacement control or stale advancement |
| Archive or restore | Session owner enforces TS-17.R13 ordering and link checks | Confirm affected scope, expose partial failures |

## How we will know it works

- FS-25.A1/A6 — desktop and phone rendered journeys, keyboard and touch, and wire
  captures. Check separate permissions and retained drafts.
- FS-25.A3/A4 — integration, restart fault injection and race tests across launch, prompt
  write, annotation append, follow, move, promotion and archive. Check exact command replay,
  source revision, reserved ID collisions, no unintended provider calls and late callback
  fencing. Stall native startup and verify parent Stop completes. Refuse the cut or
  replay past it and verify one side chat started from the transcript.
- FS-25.A5 — signed-in packaged Claude and Codex, plus paired-device checks. Exercise
  a busy first turn, native resume, independent work and Stop. Record a
  receipt per provider for a native fork through K while K+1 runs, checking replay
  before follow delivery. Test the standard cursor from a fresh adapter first and
  follow TS-17.R3's approval gate if only metadata works.
  The interactive mockup in shared resources is illustrative only.
