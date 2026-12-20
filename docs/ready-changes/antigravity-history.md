# Clone, fork and edit Antigravity conversations

**State:** Fixture-backed implementation complete. AGY-HISTORY-1 through -4 are closed.
All four FS-09.A62 routes await separate packaged, signed-in qualification.

**Why:** Complete the operator-requested Antigravity expansion.

**Relevant requirements:** [FS-09.R94/A62](../specs/features/FS-09-backends.md#expanded-antigravity-support),
[TS-04.R132](../specs/tech/TS-04-integration-protocols.md#antigravity-integration-by-operation),
FS-01.R36/R61/R63/R64, TS-01.R35/R51, TS-02.R69/R72, TS-04.R110/R115–R117/R126–R129.
INV §§1, 4–6, 12, 15, 17, 19, 20, 22–24.

## Outcome

Clone creates an independent conversation at the latest completed turn. Fork from here creates one
at the proven selected turn. Edit of the first sent message restores its original starting context.
Editing a later eligible message rewinds that same native conversation and regenerates once. Files
already changed remain as they are. Availability and recovery reasons distinguish the four
operations.

## Included work

1. Fixture-backed head Clone and latest-reply Fork from here. Wire the shared per-route decision
   through runtime, state, HTTP and UI. Prove source admission fencing and runtime recheck,
   child identity and setup, publication and rollback.
2. Fixture-backed first-message Edit using the existing original-context replacement and
   receipt. Prove the fork prerequisite, separate replacement gate and attachment retention.
   Neither of these first two slices requires a historical point or a rewind implementation.
3. Fixture-backed earlier Fork from here with one format per qualified profile and complete
   selected-turn evidence. Exercise both wrong adjacent cuts with duplicate replies.
4. Fixture-backed later Edit. Reuse the existing rewind reservation and receipt with
   Antigravity-specific read-back evidence. Exercise both sides of the cut and unknown
   delivery through restart.

Implementation touches internal/server/{clone,edit}.go, internal/state/edits.go,
internal/runtime/{fork,cursor,chat}.go and the existing message actions.

## Dependencies

Use the existing native-rewind implementation for lifecycle and recovery ownership. These
slices do not depend on retirement of the Claude/Codex compatibility path. Production
availability remains gated per route by FS-09.A62. The recorded 1.5.20 initialize-only
probe lacked fork and AIR rewind. Later documented fork variants are qualification
candidates. Provider work is a separate packaged signed-in run by the provider qualification
operator in an isolated disposable conversation and workspace using existing sign-in.

## Transition and recovery checks

| Event | Next state and durable owner | Observable result |
|---|---|---|
| Fresh start, Resume, reconnect or advertisement withdrawal | Runtime republishes current decisions under the new or updated binding | Stale support is withdrawn; stale requests cannot reach a history RPC |
| Fork admitted against the frozen source | Fork attempt owns the fence and candidate obligation | Child stays private through verification |
| Source advanced, head failed/cancelled or point unavailable before fork | Admission refuses | No fork RPC or child; independently eligible actions remain available |
| Wrong cut, source-ID echo, setup refusal or Stop/Cancel that wins before publication | Candidate aborts through attempt-owned rollback; only a proved child can be deleted | No child is published and source identity and history remain intact |
| Fork reply lost, runtime interrupted or Chuck restarts before publication | Fork attempt resolves exact child ownership/disposal or proves non-persistence; otherwise holds | No visible child and no duplicate retry while unresolved |
| Fork publication commits; response lost or late callback arrives | Committed attempt owns the single child; stale callbacks have no authority | Refresh reveals the original child and its lineage |
| First-message preparation refused, interrupted, stopped or cancelled before commit | Existing Edit owner aborts a staged candidate or refuses before acceptance | Original context remains active; accepted replacement text is recoverable |
| Later Edit sends the cut; definite refusal or read-back proves uncut | Durable rewind owner aborts | Original history with Edit again/Discard and zero replacement input |
| Reply lost, runtime exits, load fails or evidence is ambiguous | Rewind owner holds; restart reads back running chats, Resume handles stopped chats | Editing status, recoverable text kept, conflicting actions and input blocked |
| Stop or Cancel after rewind dispatch | Stop leaves read-back to Resume; Cancel cannot withdraw the cut | No extra rewind or replacement prompt |
| Qualified success or read-back proves exact cut | Existing Edit owner commits one revision, then hands off to the ordinary receipt | Same native ID, one revised history and at most one replacement dispatch |
| Replacement acknowledgement lost, quota hold or late result | Ordinary receipt and applicable quota owner settle; stale generation cannot decide the edit | Explicit recovery for unknown delivery, normal quota hold, zero automatic duplicate prompts |

## How we will know it works

Run the FS-09.A62 cases through fixture wire, state and actual UI/API admission. Include
head-only, head without fresh replacement, historical without rewind, rewind without the
Edit fork prerequisite, and withdrawal/replacement cases. Measure native RPC counts and
independently inspect retained/excluded history, exact child cleanup, revision and prompt
receipt counts. Verify ordinary approvals and the existing Claude/Codex paths. Capture the
desktop refusal and Edit recovery journey against fixtures.

Record separate FS-09.A62 packaged receipts for the head route (both entry points), first Edit,
earlier Fork and later Edit. Each names the executable, ACP interface, auth scope, exact supported
variant, confirmed provider effect and interruption outcome. A fixture demonstrates Chuck's
handling only. Leave any variant without equivalent signed-in evidence unavailable.
