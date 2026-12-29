# Import Antigravity models during first-chat setup

**State:** Waiting to start
**Why:** [Issue #13](https://github.com/AsaphNoam/Chuck/issues/13) and confirmed first-chat automation.
**Relevant requirements:** [FS-09.R106–R108, A73–A74](../specs/features/FS-09-backends.md#antigravity-model-import),
FS-04.R62–R63, [TS-03.R100](../specs/tech/TS-03-http-api.md),
[TS-04.R150–R151](../specs/tech/TS-04-integration-protocols.md#antigravity-model-discovery-before-chat),
INV §§1, 3, 5, 8, 11–12, 16–17, 20, 22–24.

## Outcome

First chat adds choices after confirmed sign-in. Settings keeps explicit Import models.
The operator can still launch with existing choices when listing fails.

## Included work

Extend the saved refresh, discovery parser and setup UI. Qualify tab-separated output
and preserve advertised JSON. Verify ACP separately. Leave unproven ACP disabled.
No startup sync, hidden chat, native configuration change or background retry.

## State and ownership

The saved backend catalog owns all durable choices. The setup visit owns attempt
and feedback state only. Settings and API imports share the same server operation.

| State and event | Next state and owner | Observable result |
|---|---|---|
| Untried, sign-in fails or is unknown | Untried, setup | Sign in and recheck, or try existing choices if unknown |
| Current eligible check succeeds or operator imports | In flight, refresh handler | One request, progress on its target |
| Check superseded or setup dismissed before dispatch | No automatic request, UI | No late selection change |
| Recheck signed out or runtime missing | Settled, original catalog | Skip listing and show repair |
| Recheck unknown after confirmation | In flight, handler | Finish one listing, show unknown readiness |
| Import invalid, refused or timed out before save | Settled, original catalog | Show recovery and allow explicit retry |
| Catalog or executable replaced | Conflict, latest catalog | Reload and recheck before retry |
| Valid list | Settled, catalog | One add-only save or unchanged, refresh choices |
| Switch or dismiss after dispatch | Handler may finish, catalog | No late feedback on another target |
| Lost reply or restart | Reconcile from catalog | Read committed choices, no queued replay |

## How we will know it works

Run A73–A74, focused parser and refresh race tests, and existing A60 launch checks.
Use recorded CLI streams including stderr help, nonzero exits, malformed and oversized
lists, deceptive headers and progress, and a broken advertised JSON command. Assert
exact commands and saved IDs independently. Exercise keyboard setup, manual Settings
recovery and stale responses in a browser. Record signed-in Mac and WSL2 results and
ACP eligibility separately from fixture results.
