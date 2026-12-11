# FS-24 — Contextual sidecars

**Status:** Partial

## 1. Purpose

Chuck can ask a temporary execution context to perform one bounded operation using a chat's
working knowledge. Follow-up formulation is the first consumer.

## 2. Behavior

- **R1 (planned)** — Chuck initiates each operation for a named consumer and originating
  conversation. It supplies the operation instructions, user input and selected evidence. Use
  the latest available effective context of that conversation at generation time, even for an
  older source. An edit, rewind or backend switch must not silently substitute another
  conversation revision. Allow bounded reads of the original retained transcript, including
  history predating compaction, and relevant authorized project material. For a follow-up,
  pass the pin and its location as input to the latest usable context. The sidecar can search
  the retained conversation for a relevant decision and read the turns around a match. Ask it
  to respect the user's stated reason for pinning, distinguish settled decisions from remaining
  questions, and preserve uncertainty when the evidence is inconclusive. Ground each claimed
  decision or outstanding question in the user's input or material available during this run.
  The run ends after returning its result; it does not watch future turns. If it finds the matter
  was addressed, the description can say how and link to the supporting passage.
- **R2** — Prefer a native, isolated fork on the originating effective provider and
  model, preserving inference cache affinity where supported. If that route is unavailable or
  unsuitable, run a temporary fresh context on the same provider/model with relevant excerpts
  and transcript access. If neither can run, return an actionable failure to the consumer.
  A busy parent may keep working; the operation can wait for a usable context boundary.
- **R3** — Return the bounded result or failure only to the requesting consumer.
  Sidecars have no dashboard card, inbox, durable agent identity or resumable Chuck chat.
  For follow-up generation, additional context retrieval is read-only. The operation may not
  modify files, dispatch work, consume a parent prompt slot, publish tool activity to the
  parent or append a completion to its conversation. Release temporary execution resources at
  completion, failure, timeout or cancellation. Only the consumer's capture, outcome and
  recovery state need survive.

## 3. Acceptance criteria

- **A1** — With a warm Claude chat and a warm Codex chat, pin an old passage corrected
  in a later turn. Verify the result reflects the correction, can retrieve a pre-compaction
  detail and uses the intended model. Record the actual route and available first-turn cache
  usage separately for each provider. Compare the parent's transcript, queued prompts, timing
  of any interruption and visible agents before and after execution.
- **A2 (planned)** — Exercise busy, stopped and unavailable-native cases. Verify immediate
  consumer capture, eventual bounded result or visible failure, excerpt-based recovery and
  zero parent wakeups. Interrupt or restart Chuck and deliver a late completion; verify that
  obsolete work cannot publish over a newer attempt or leave a persistent agent.

## 4. Deviations & open decisions

Provider access and cache reuse require separate live evidence for each supported route.
The [TS-15 §5 receipt](../tech/TS-15-contextual-sidecars.md#5-deviations--open-decisions)
records the live warm-chat passes and the limits of the available cache counters. Context
retrieval currently covers the originating transcript. Authorized live project reads remain planned.

## 5. Traceability

Planned implementation contract: [TS-15](../tech/TS-15-contextual-sidecars.md). FS-23 consumes
this capability. The persistent operator fork remains governed by FS-01.

**Codex.** Release inputs pin Codex 0.172.0 and Codex ACP 2.13.0 with Chuck patches. Native
app-server supports a pathless ephemeral fork. Its experimental prediction option requires a
loaded, persisted parent in the same app-server and inherits effective settings and tools.
Upstream tests check matching prompt cache keys on mock model requests. Chuck's existing ACP
fork starts another adapter process. A sidecar therefore needs separate evidence of access to
the loaded parent, restricted child effects and actual cached-input usage. The existing
persistent-fork measurements in TS-04.R129 concern a different operation.
[Native protocol](https://github.com/openai/codex/blob/rust-v0.172.0/codex-rs/app-server-protocol/src/protocol/v2/thread.rs)
and [fork tests](https://github.com/openai/codex/blob/rust-v0.172.0/codex-rs/app-server/tests/suite/v2/thread_fork.rs).

**Claude.** The native forked subagent shares the parent's model, history and tool definitions,
can run concurrently, and ordinarily reports its result back to the parent. Chuck's pinned
Claude ACP 0.115.1 / SDK 0.3.337 integration can observe native children. Its existing
session fork is a separate operation. No Chuck-initiated native child launch with private
result collection has been verified. The SDK's side-question control is a lead only; the pinned
adapter does not issue it. A warm-prefix hit alone would not establish the required isolation.
[Native fork and result delivery](https://code.claude.com/docs/en/sub-agents#fork-the-current-conversation)
and [cache behavior](https://code.claude.com/docs/en/prompt-caching#subagents-and-the-cache).
