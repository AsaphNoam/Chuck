# Display Antigravity quota and recover interrupted work

**State:** In progress. Independent verification closed AGY-QUOTA-DESIGN-1 through -3 in
`084641a5`. Fixture-backed projection and shared recovery work may proceed. Live display,
known-reset recovery and isolated-check recovery qualify separately under FS-09.A61.

**Why:** Complete the operator-requested Antigravity expansion.

**Relevant requirements:** [FS-09.R93/A61](../specs/features/FS-09-backends.md#expanded-antigravity-support),
[TS-04.R131](../specs/tech/TS-04-integration-protocols.md#antigravity-integration-by-operation),
FS-09.R80/R83, FS-01.R40/R43/R44/R48/R49/R59, FS-20.R64/R66, TS-03.R85,
TS-04.R96/R97/R109/R111/R115–R117, TS-10.R39–R47. INV §§1, 5, 6, 11, 12, 15, 18, 20, 23.

## Outcome

Desktop and phone chat details, the phone agent bar and active-backend project rings show the
applicable model group's allowance and reset when known. Details label count-only allowances and
last observation. The phone groups running agents by backend, effective scope and model group. On a
proven quota interruption an eligible agent, task, stage or room uses the existing continuation
policy and cancellation controls.

## Included work

Ship the read and four displays as a verifiable slice. Then bind the provider failure and reset
evidence to existing interruption ownership and exercise agent, task, pipeline and room recovery.

Implementation touches internal/runtime/quota*.go, internal/state/subscription_quota.go,
internal/server/quota_*.go, ui/src/components/chat/SubscriptionQuotaDisclosure.tsx and
ui/src/remote/{AgentScreen,QuotaHpBar,ProjectQuota}.tsx.

## Qualification and evidence

| Operation | Gate and current disposition |
| --- | --- |
| Display | May proceed independently once an identified candidate qualifies the bounded standalone read, ACP account/route equivalence and exact model-group join. Use isolated native evidence, including a dedicated signed-in subscription profile if needed to see real usage and compare ACP attribution, with sanitized fixtures for Chuck's projection. Existing personal credentials need no change. Generic help, unsigned fixtures and provider release notes alone leave the route unavailable. |
| Recovery with known reset | Held pending packaged signed-in acceptance on the selected build and route. Capture a real typed current root-turn quota terminal result, authoritative applicable reset evidence, selection equivalence through Resume and one legitimate same-owner continuation. |
| Recovery by isolated check | Held independently pending packaged signed-in acceptance of the real terminal carrier and a real same-account/route, same-model check with provider-enforced isolation, typed result and exact cleanup or proven non-persistence. Observe one current-owner continuation. If the reset path qualifies first, the check path remains held. |

Neither operation depends on model import. Qualification never requires a change to a live personal
profile, login, installation or provider limit. The passive command and any optional isolated
check have independent provider evidence and retain ordinary approvals on original work.

At Chuck source `7a573b77`, `internal/server/provider_runtime.go` calls
`providerexec.AdapterForBackend`, which resolves the model/backend/dashboard PATH and discovery
fallbacks in `internal/backend/providerexec/providerexec.go`. The composed launch in
`internal/server/lifecycle_start.go` records the resolved path as `ProviderExecutable`, and
`internal/runtime/chat.go` uses it as the executable serving ACP. Trace the
actual selected path and resolved target per launch and candidate, since the resolver preserves
symlinks and another saved route can select a different executable. A shell PATH result alone
does not establish the executable of an already running dashboard session.

The installed discovery baseline on Darwin arm64 was `/Users/mcnoam/.local/bin/agy` 1.5.20,
SHA-256 `5928eb6cde4b8d0bdf40808e5b9ced4769ed1ca3ca9d95e2344678ef0bebbf14`. The direct
`--version`, `--help` and `usage --help` probe used empty temporary HOME, XDG and cwd,
minimal PATH, closed stdin and an eight-second deadline. Both help invocations returned the
same generic 3,511-byte flag help with status zero. No login, usage read, ACP session or turn
ran. The shared review evidence is in `antigravity-quota-design-review/README.md`.

The [1.5.22 release entry](https://antigravity.google/docs/changelog/?tab=cli&version=1.5.22)
introduces standalone usage. The [usage contract](https://antigravity.google/docs/cli/commands/usage/)
documents JSON, group windows, percent or count and the Gemini API-key exclusion. The
[1.5.31 release entry](https://antigravity.google/docs/changelog/?tab=cli&version=1.5.31)
documents conversational ACP `/usage` without a model call. It remains outside FS-09.R83.
Qualification must still account for profile changes and possible ACP auth rebind, since
launch environment equality cannot establish current identity. These sources leave the exact structured
group join, account/route binding, terminal failure carrier and reset/check semantics unproved.
At the pinned Chuck revision, `internal/runtime/session_failure.go` offers a negotiated decoder
seam. Antigravity needs native evidence for that or another typed carrier. The existing routing,
reset and isolated-check branches in `quota_snapshot.go`, `quota_reset.go`, `quota_check.go`
and `internal/server/quota_check.go` supply shared ownership seams, with no qualified
Antigravity behavior. `internal/server/quota_dispatch.go` currently checks selection for
check-ready only. Both recovery routes need the new selection guard.

## Recovery transitions

Use the existing chat lifecycle and quota-intent owner. A probe owns only its bounded
process/session/cwd and cleanup record, with no original agent, mailbox or turn advance. The
original work uses the ordinary composed Resume, ACP status and terminal settlement, shared
fan-out, registration and teardown. Capability is withheld for unqualified routes (INV §6).

| Event | Next state and durable owner | Observable result |
| --- | --- | --- |
| Current root turn settles with qualified terminal exhaustion | Quota intent before generic settlement, owned by the chat episode, exclusive task assignment, current run/stage assignment, or room phase/opportunity and its stage link. Preserve failed room attempt as history. | Show the quota interruption. No task result, stage advance, room charge or publication. Warnings and stale or child frames do not enter this transition. |
| Applicable reset, qualified check, or missing evidence | Schedule the same episode at reset + 60 seconds, or admit a separately qualified check on the existing hourly schedule within the six-check chain limit. Otherwise hold for attention under the same owner. | Show scheduled or held status. Uncertain reset evidence provides no schedule, and intervention remains manual. |
| Due or ready, including stopped chat | Claim with the existing revision/attempt CAS, recheck owner, policy, capacity and live/frozen Resume selection, and recheck provider-confirmed account/route/model/group after resume and before original-work delivery. Busy capacity defers. Changed or unprovable selection holds. | At most one provider dispatch for the admitted attempt. Room continuation takes a linked attempt and fresh submission authority. No continuation notice merely for a claim or resume. |
| Accepted Stop/cancel, policy disable or owner closure/replacement | Invalidate the affected episode/claim through the existing control edge. Cancel a running check or pending resume, retain exact cleanup, and fence a result even if it arrives after replacement. If provider admission wins first, ordinary cancellation owns the already admitted turn. | Zero original-work dispatches when invalidation wins. A refused Stop/owner control leaves the captured wait or claim eligible under the remaining guards. |
| Check returns, or a read returns late | Revalidate captured generation/binding for display, and owner/episode/revision/attempt and cleanup for check readiness. Failed or lost cleanup holds. A cancelled or replaced owner stays settled. | Late output cannot restore an old projection, grant readiness, rearm work or settle a replacement. A successful check alone issues no work notice or result. |
| Restart before provider admission | Reconcile the recorded owner before generic recovery. Rediscover waits and revalidate selection proof. Readmit a provably unstarted claim only under current eligibility. A started check with no result consumes its allowance and holds after exact cleanup. | Same owner retains the episode. Missing durable binding or cleanup evidence stays visible for attention. |
| Restart after uncertain original-work delivery | Retain the owner and hold for attention under TS-10.R43/R47. Corroborated progress/settlement uses the existing receipt and exact execution tuple. | No automatic replay or duplicate notice, task result, stage advance or room publication. |
| Current continuation progresses or settles | Corroborated progress writes one existing Chuck notice. Success settles, renewed quota follows chain limits and authoritative evidence, and failed start or non-quota failure holds. | Manual controls and ordinary approvals remain available under their existing eligibility. |

## Acceptance evidence

- Exercise all four displays and API/SSE using a qualified candidate and sanitized fixtures.
  Cover two routes under one backend, siblings in a group, a second group, unknown/ambiguous native
  IDs, account rebind and confirmed model change during a delayed read. Assert one read in flight
  per scope, bounded malformed/timeout handling, stale only with proven attribution, real zero,
  counts without denominators, absent/expired reset, unsupported/API-key and stopped views with
  zero provider invocations. Preserve Claude and Codex projections. Record candidate binary
  identity, native help/schema, redacted route and model evidence, and absence of conversation,
  model prompt or approval effects.
- Through real ACP transport fixtures, cover typed root exhaustion versus warning, recovered
  retry, generic throttling, old/child terminal frame and intervention. Cover conflicting,
  incomplete, stale and wrong-scope resets, all applicable windows and precedence, mismatched
  stopped Resume, check disposal failure, and late results after accepted or refused controls.
  Inject cancellation during read/check and resume, and restart on both sides of delivery.
  For chat, task, task-backed stage, room and room-backed stage, assert durable owner, actual
  original-work dispatch count and exact notice/result/charge behavior. A legitimately admitted
  continuation dispatches once and gets one notice after progress. An invalidated or held claim
  dispatches zero times and an uncertain delivery is never replayed.
- Capture the independently qualified signed-in recovery receipt for each enabled recovery path,
  including current selection and owner, native outcome, reset provenance or check cleanup and
  one continuation with ordinary approval for an ambiguous Chuck-tool identity. Fixtures and
  display evidence alone leave recovery held.
