# Add Google Antigravity CLI as a supervised chat backend

**State:** Waiting to start
**Why:** The operator approved opt-in Google Antigravity chat with an installed CLI, personal
Google sign-in and Gemini models on 2026-11-29.
**Relevant requirements:** FS-09.R87–R88/A56, TS-04.R115–R117. Reuse FS-03.R18/R40,
FS-18.R17, TS-04.R4/R7/R22/R41–R43/R47/R50 and INV §4/§6/§12/§17/§19/§20/§23.

## Outcome

Add Antigravity in Settings and use it in New Agent, the operator API and configured automated
work. Chuck retains the catalog, assignment state and transcript; Antigravity owns sign-in and
the native conversation. No new backend is inserted into fresh or upgraded catalogs by default.

## Verified provider boundary

On macOS arm64, the official updater's SHA-512 matched `agy` 1.5.20. The released CLI ran
against a loopback model fixture with a temporary profile and placeholder API key. The primary
model request contained native instructions, Chuck's appended marker and a rule from an extra
workspace directory. An explicit model change reached the selected model endpoint. The CLI
streamed a reply; a tool returned its result over scoped HTTP after a single-use approval.
Deny and cancel issued no tool call. Native load in a fresh process replayed history but
reverted to the default model. Explicitly reapplying the saved choice restored it on the wire.
[Google's ACP integration guide](https://antigravity.google/docs/ide/extensions/acp/)

A follow-up on the same fixture supplied an exact tool rule through the CLI's top-level
`--settings` before `acp`. The session worker still requested approval. Neither that invocation
nor the flattened tool name observed in the permission frame proves the exemption in R117.
Start implementation by verifying exact origin under ordinary approvals. If the installed CLI
cannot establish it, keep unattended support gated and record the provider boundary.

## State and ownership

| Event | Owner and resulting state | Observable result |
|---|---|---|
| Add backend | Existing catalog store creates one starter through item-scoped creation | Usable settings remain saved even if the executable or sign-in needs repair. |
| Launch, wake, task or stage start | Existing start/admission owner prepares one runtime generation; publish and admit work only after session creation or load and model confirmation | The first prompt uses the selected model and workspace. |
| Startup failure or native load refusal | Shared teardown releases candidate workers and the scoped registration; the existing durable session or task owner retains the failure/retry state | Bounded repair guidance, no prompt or substitution of a fresh native conversation. |
| Stop or crash, then restart/resume | Existing lifecycle owner retains the saved agent, cwd, native ID and transcript; a new runtime generation loads and reconfigures it | Replayed history appears once. Rejected model selection leaves the conversation available for retry. |
| Approval, rejection or Cancel during a turn | Current generation's shared permission and turn owners settle the response once | Allowed tools can run. Rejection or a winning cancellation leaves that pending tool unexecuted. |
| Runtime replacement, late reply or provider refusal | Existing generation fencing and task/turn settlement handle teardown and recognized errors | Only the current owner can deliver a prompt, resolve a permission or publish a task result. |

## How we will know it works

- Cover opt-in catalog creation, current defaults, validation, chat-only capability reporting,
  packaged executable resolution and setup errors through Settings and the API. Prove fresh
  and upgraded homes acquire no unsolicited backend. Verify other backend behavior is preserved.
- Exercise the real shared start and resume paths with a peer that resets the model on load.
  Include missing, wrong and silent readback, lost transport, late replay and an automated
  first prompt. Assert zero prompt delivery on failed preparation. Check detached streaming,
  crash/Stop cleanup of both the ACP front process and session worker, and stale-token revocation.
- With a personally signed-in, pinned CLI launched by packaged Chuck, complete FS-09.A56. Prove a
  real task result is accepted without human tool approval under the ordinary policy. A tool
  on an unrelated server still requires its normal approval. Verify real approval, denial,
  cancellation, model selection and resume through Chuck. Keep this external gate open until
  observed; the fixture above establishes protocol feasibility only.
