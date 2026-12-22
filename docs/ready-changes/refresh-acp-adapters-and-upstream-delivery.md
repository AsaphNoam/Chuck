# Refresh ACP adapters and upstream delivery

**State:** Implementation reviewed in `e534cbbd`; all five ACP-REFRESH findings repaired in
`d372f364` and confirmed by an independent fix check. Credentialed FS-09.A57–A59 acceptance
remains owed in [ACCEPTANCE-GATES.md](../features/ACCEPTANCE-GATES.md).
**Why:** Operator requested an ACP/wishlist assessment on 2026-12-08, invoked `/design-feature`
and confirmed the compatibility-first scope. Larger capabilities are separate ideas.
**Relevant requirements:** FS-09.R89–R91/A57–A59; TS-04.R119–R122, qualified R62/R69/R79/
R109–R110/R113–R114/R118; TS-06.R37 and finite matrix R31; INV §1/§2/§4/§5/§6/§8/§9/§10/
§11/§12/§15/§16/§17/§18/§19/§20/§22/§23/§24.

## Outcome

Chuck packages Claude ACP 0.115.1 and Codex ACP 2.13.0 with compatible pinned native dependencies,
retaining ACP v1 and the existing chat, coordination, settings and recovery contracts. Upstream
idle-safe steering replaces the local Codex steering patch. Initial settings and additive
instructions replace local delivery only where their effective behavior is equivalent.

## Included work

- Refresh dependencies, assembled artifacts, integrity proofs, manifests and documentation together.
- Rebind managed Steer verification and fork identity checks, including older recorded points.
- Preserve AIR child events, blocking question semantics, scoped HTTP MCP and existing owners.
  Reject Codex async-marked forms with a protocol error before admission; prove the adapter
  sends no feedback/steer/new turn on that error (TS-04.R119).
- Audit/rebase the six remaining patches under TS-04.R122; retain complete-turn proof and typed
  quota read unless an independently tested equivalent replaces them.
- Share initial config and prompt delivery at the existing preparation boundary; keep bounded
  post-session verification and the existing instruction overlay on restore. Required model/effort
  remain fail-closed; unavailable/refused Fast retains its normal-speed fallback.

The seven follow-up ideas cover cursor Edit/Fork, standard subagents, MCP-over-ACP, read-only
native sessions, async questions, model discovery and ACP v2. No rollout, installer execution,
native-history migration or new user interface is authorized by this design.

## Suggested slices

1. Reproduce target-adapter contracts and record each patch disposition. Resolve every preserving-
   parity problem before changing the managed runtime baseline.
2. Rebase needed patches, packaging and integrity checks as one reproducible runtime update.
3. Adapt existing delivery/verification seams, keeping required-setting admission and optional
   Fast fallback.
4. Complete focused automated/assembly checks and the bounded native-provider acceptance runs.

## How we will know it works

FS-09.A57–A59 and TS-06.R37 define closure. Run normal Go/build/spec checks, focused races and
retained assembly contracts against the exact staged artifacts. Keep TS-06.R31's four-combination
limit. Native fixtures prove wire behavior; credentialed runs prove persona, model, quota and
retained context. Record missing provider/device receipts as owed, independently of passing
synthetic checks. Design review does not establish live-provider compatibility.

## State and ownership

No new durable state is added. These rows constrain changes to existing preparation, receipt,
question, quota and Edit ownership. Ordinary settled states remain under their current contracts.

| State | Restart | Stop or cancel | Owner replaced | Input refused or failed | Quota or timeout hold | Late callback from previous owner |
|---|---|---|---|---|---|---|
| Preparing new/load/fork | Existing start recovery owns the saved request; reconstruct from frozen contract, no automatic prompt replay | Cancel startup; ordinary teardown releases the candidate registration | Current lifecycle claim fences the old candidate | Fail before prompt; retain original conversation and input | Bound setup; fail with existing source/stage guidance, keep input | Ignore stale generation; never publish settings into its replacement |
| Steer awaiting outcome | Existing receipt retains uncertainty; no inference of no-consumption | Existing cancel/receipt rules own resolution | Old generation cannot admit a successor | `promptRequired` retains host ownership until ordinary admission; an uncertain RPC retains its uncertain receipt | Existing turn/quota admission blocks successor while held | A reply may settle only its original receipt and executing turn |
| Prompt absorbed into background cycle | Existing crash/input recovery; no fabricated completed turn | Adapter cancellation and existing exit drain resolve their own waiters | Generation and executing-turn identity fence settlement | Exact UUID completion resolves once; unrelated results resolve nothing | Existing terminal quota classifier owns the hold; timeout is not success | No duplicate settlement, task result or usage charge |
| Question pending | Existing R118 cancels the process-lifetime waiter; journal preserves outcome | Existing shared gate resolves by kind | New process inherits no old waiter | Invalid answer leaves it pending; single claim owns valid answer. An async-marked request fails before this state, with no feedback turn | Existing five-minute timeout skips; quota settles at turn boundary | Old request id/generation cannot claim a new question |
| Edit candidate preparing | Existing original context remains selected until verified commit | Teardown candidate; original history retained | Lifecycle claim rejects stale candidate | Missing complete-turn/replay proof refuses Edit; delete candidate best-effort | Bounded preparation, no candidate prompt | Old candidate cannot replace a newer conversation revision |
| Quota continuation held | Existing durable quota episode owns restart recovery | Existing manual-control/cancel rules remain authoritative | Existing episode/turn claim fences replacement | Read failure preserves prior observation; it grants no new continuation authority | Existing due-time and admission rules own continuation | Old generation cannot publish a new scope's quota or admit work |

## Design evidence

- [Upstream steering](https://github.com/agentclientprotocol/codex-acp/blob/v2.13.0/docs/steering.md)
  specifies the requested idle no-consumption response.
- [Session options](https://github.com/agentclientprotocol/codex-acp/blob/v2.13.0/docs/session-options.md)
  specifies ordered initial config and skipped selections; readback remains necessary.
- [Additive instructions](https://github.com/agentclientprotocol/codex-acp/pull/653) documents
  changed-instruction visibility at compaction and rejected busy changes.
- [Codex async forms](https://github.com/agentclientprotocol/codex-acp/blob/v2.13.0/src/CodexAsyncQuestions.ts)
  share the ordinary form capability; decline/cancel generate feedback, while an RPC error does
  not call the reply path. [Claude option preview](https://github.com/agentclientprotocol/claude-agent-acp/blob/v0.115.1/src/v1/acp-agent.ts)
  can start a query and run hooks, so this refresh sends initial values without preview.
- [Claude child sessions](https://github.com/agentclientprotocol/claude-agent-acp/blob/v0.115.1/docs/subagent-sessions.md)
  and [Codex child sessions](https://github.com/agentclientprotocol/codex-acp/blob/v2.13.0/docs/subagent-sessions.md)
  retain AIR legacy events on v1; standard event migration remains a follow-up.

Independent lifecycle-design check completed 2026-12-09 by a fresh-context reviewer. The review
checked ownership/restart, negotiated legacy children, async rejection, instruction delivery and
Edit/Fork boundaries against existing contracts and pinned upstream sources. Its Fast-fallback
conflict was corrected in FS-09.R90/TS-04.R121 and rechecked. No open design blockers remain.
This is design evidence only; exact artifact, runtime race and credentialed checks remain for work.
