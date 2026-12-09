# ACP refresh — patch dispositions (TS-04.R122)

Temporary sequencing record for
[Refresh ACP adapters and upstream delivery](../ready-changes/refresh-acp-adapters-and-upstream-delivery.md).
Remove when the change finishes; the specs, patches and Git history then carry the result.

Audited 2026-12-09 against npm tarballs `@agentclientprotocol/claude-agent-acp@0.115.1`
(`dist/v1/acp-agent.js` source SHA-256 `8c0ffac5…035d`, `dist/fork-session.js` `42797d5f…98fc`)
and `@agentclientprotocol/codex-acp@2.13.0` (`dist/index.js` `a1c465ed…a23b`). Both depend on ACP
SDK 2.12.x; Claude on Agent SDK 0.3.337; Codex ACP on `@openai/codex ^0.172.0`.

| Patch | Disposition | Evidence |
|---|---|---|
| Codex idle-safe steering | **Remove; upstream replaces it (R120).** | `executeOrQueueSteeringRequest` takes no turn-start reservation for `promptRequired`; `performSteeringRequest` returns `{outcome:"promptRequired",reason:"noRunningTurn"}` when no steerable turn exists, a compact/review/cancel is active, or injection loses the completion race; a running turn returns `injected`. `parseSessionSteerParams` rejects any other `idleBehavior`. Advertisement is still only `_meta.steering.supported`, so Chuck keeps managed-artifact verification. Plan-approval outcome (`promptRequired` vs `failed`) and the race need the R120 real-adapter contract. |
| Claude background quota | **Rebase.** | The autonomous-result branch still settles a held turn as success without converting a root usage-limit result. The rebase guards `message.origin?.kind`: 0.115.1 can deliver an origin-less aborted result there. |
| Claude quota read | **Rebase.** | Upstream has only the `/usage` text presenter and per-turn token `_meta.quota`; no typed paired-window read. SDK 0.3.337 keeps the usage call and `skipBehaviors`; windows add `utilization_precise` (ignored by the Go decoder unless needed). |
| Codex quota read | **Rebase.** | No upstream account rate-limit passthrough. The route now resolves its agent through `getAgent(ctx.params)` like neighbouring session routes. |
| Claude complete-turn fork | **Rebase, plus two hunks.** | `unstable_forkSession` now opens the fork itself and returns only `{sessionId, modes, configOptions}`; an added hunk carries `_meta.chuck.completeTurn` through, and another deletes the copy best-effort when opening it fails, since the client never receives that id (ACP-REFRESH-CLAUDE-FORK-CLEANUP-1). `forkClaudeSession` no longer takes `dir`; the rebased proof loads history without it and filters rewound branches. The turn-attachment allowlist is re-derived from the bundled CLI 2.1.337 validator set (131 types, a strict superset of 2.1.286's 103); an unknown type still fails closed. |
| Codex complete-turn fork | **Rebase.** | Upstream's cursor fork carries no complete-turn proof; `readAirForkPoint` is unchanged apart from an import alias. Proof remains on the v1 fork response only. |
| Claude absorbed prompt | **Rebase.** | Echo-less and unstamped absorbed prompts still never settle on the unpatched target. New upstream behaviour settles results stamped with `user_message_uuids` natively; the regression fixture splits stamped (native) from unstamped (patched). Whether the bundled CLI stamps the original incident remains a live receipt. |

Retained patches apply in the order above per adapter with `patch --fuzz=0`. Slice 2 assembled
the staged darwin-arm64 runtime (`scripts/release/assemble.sh`, Node 22.22.0 archive at its pinned
hash): every pinned stage hash matched, all retained contract tests plus the new
`test-codex-steering-contract.mjs` (idle, running, starting, completion race, stale running turn,
cancel/compact/review, refused running steer) and `test-codex-async-question-contract.mjs` passed
against the final artifacts, one Codex package resolved, and both bundled providers ran (Claude
Code 2.1.337, Codex 0.172.0).

## Other target findings used by later slices

- **Subagents (R119):** both adapters choose the legacy `subagent_spawned`/
  `subagent_state_update` route when the client offers `nativeSubagentSessions` in the AIR list
  (or is an AIR client offering standard `subagents`). Live/replay capture remains owed.
- **Async questions (R119):** Codex sends async forms as `elicitation/create` with
  `_meta.codex.delivery:"async"`. A JSON-RPC error reply is only logged; decline/cancel produce
  model feedback through the steering queue. A `-32602` rejection is therefore side-effect free
  at source level; the real-adapter test still owes proof.
- **Initial options (R121):** both apply initial `configOptions` in request order on
  new/load/fork, skip unknown/refused values and return the resulting options. Duplicate ids fail
  `-32602` before a session exists. Claude's `session/options` starts a query and runs
  SessionStart hooks, so it is not called.
- **System prompt (R121):** Codex advertises `sessionCapabilities.systemPrompt:{}` and accepts
  only text `append`, composed after the developer-instruction baseline. Claude keeps its
  existing `_meta.systemPrompt` append route unchanged.
- **Claude executable minimum (TS-06.R37):** an explicitly selected executable needs Claude Code
  2.1.328 (2.1.326 for stdin MCP); the adapter detects it reactively from the startup error.
- **Codex CLI:** the direct pin moves to 0.172.0 so the dependency range dedupes to one package.
