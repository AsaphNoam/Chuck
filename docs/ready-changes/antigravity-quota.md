# Display Antigravity quota and recover interrupted work

**State:** Waiting to start

**Why:** Complete the operator-requested Antigravity expansion.

**Relevant requirements:** [FS-09.R93/A61](../specs/features/FS-09-backends.md#expanded-antigravity-support),
[TS-04.R131](../specs/tech/TS-04-integration-protocols.md#antigravity-integration-by-operation),
FS-09.R80/R83, FS-01.R40/R59, FS-20.R64/R66, TS-03.R85, TS-04.R109, TS-10. INV §§1, 5, 11, 15, 18.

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

## Dependencies

Display needs a qualified noninteractive quota source. Recovery has its own reset/recheck gate.
Neither waits for model import.

## How we will know it works

Use sanitized fixtures and packaged signed-in usage reads to exercise group sharing, two model
groups, separate routing, count only, zero, absent reset, stale data, model switch and unsupported
CLI. Inspect desktop and phone, including stopped agents. Drive a quota interruption through cancel,
restart, owner replacement and a late callback; prove at most one continuation. Show the work
remains held for unknown evidence.
