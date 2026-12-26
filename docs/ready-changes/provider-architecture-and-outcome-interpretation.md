# Isolate provider decisions and preserve prompt interpretation

**State:** Implementation review closed. Signed-in provider
[acceptance](../features/ACCEPTANCE-GATES.md) remains open.
**Why:** The operator wants provider changes isolated from session, turn and continuation orchestration.
**Relevant requirements:** [TS-04.R139–R145](../specs/tech/TS-04-integration-protocols.md#provider-decisions-and-prompt-evidence),
TS-04.R12/R22/R54/R86/R96–R97/R101/R105/R107/R109/R111/R116/R121/R126–R128/R130–R133/R135,
TS-01.R40/R42/R57–R58, TS-10.R39–R45, TS-15.R1–R10,
FS-09.R8/R13–R15/R60–R63/R79–R80/R83/R93–R95/R97,
FS-01.R7/R10–R15/R36/R40–R45/R48–R51/R53/R55/R57/R59/R61/R63–R64,
FS-03.R8–R11, FS-06.R34, FS-24.R1–R3,
[INV](../features/INVARIANTS.md) §§1–2, 4–6, 11–12, 17, 19–20, 22–24.

## Outcome

A maintainer can change a provider refusal format and prove its interpretation without
editing session, turn or continuation dispatch. Keep current wire shapes, behaviors, data
lifetimes and qualification gates. No change of durable owner, waits or execution authority.

## Prompt characterization

| Adapter | Reviewed evidence |
|---|---|
| Claude ACP | The release's 0.115.1 initialize capture advertises AIR failure. The pinned `session-failure-extension.js` publishes the record under update metadata and `acp-agent.js` attaches terminal failure metadata to `end_turn`. The 0.85.1 result fixture covers the older envelope. Claude billing-kind evidence is only valid in the Claude RPC carrier. |
| Codex ACP | The release's 2.13.0 initialize capture advertises AIR failure. In the pinned entrypoint, `createSessionFailureUpdate` and `getTerminalSessionFailureMeta` produce update and result evidence. `completeSuccessfulTurn` clears a recovered warning for the active turn. The 2.1.1 update fixture covers the older envelope. Only the Codex RPC carrier accepts `codexErrorInfo: usageLimitExceeded`. |
| OpenCode ACP | Neither terminal RPC carrier qualifies. The shared AIR decoder alone supplies no new negotiated support, isolated check or sidecar route. |
| Antigravity ACP | Neither terminal RPC carrier qualifies. Generic AIR failure does not arm quota recovery. The source-bound server fixture checks fixed live and retained feedback, diagnostic correlation and absence of provider markers. |

The RPC-carrier test enumerates `backend.Types()`. The initialize fixtures under
`internal/runtime/testdata/acp-init` are release captures. Reordered revisions,
provider conflicts and the Antigravity failure markers are synthetic parity inputs.

## Independent checkpoint

Checks and sidecars use pure interpretation with their respective R140 precedence.
Claude and Codex subscription display decoding is isolated from availability projection.
Their time-only reset conventions are bound at the reset resolver before shared clock validation.
Checks and sidecars share the exact disposal offer, Codex title requirement and Claude
non-persistent session setup. The sidecar opening policy builds the Claude and Codex
parameters and verifies Codex read-only and ephemeral evidence. Antigravity retains
its separately qualified allocation and proof.
The desktop lookup exposes exact terminal eligibility and uses the existing reason at
current call sites. The launch and resume comparisons use existing server and desktop
fixtures, including separate source restoration evidence.

Focused runtime cases, loopback Antigravity API tests, the desktop selection rerun,
spec checks and the Go and UI builds passed.
The independent follow-on findings closed in `3e74c5ba`. The integration checkpoint
builds on the reviewed shared opener `123e609d`.

## Runtime integration

Chat and activation share failure selection with checks and sidecars. Chat retains
the selected failure and derives quota at the existing turn settlement claim.
Provider RPC carriers and subscription reset evidence have their own decoding
paths. The shared opener binds New, Load and Fork startup fields, advertised
requirements, model configuration and safe failure guidance by adapter.

History admission and proof are checked per operation. The standard cursor and
legacy fork paths retain their separate proof, and Antigravity checks the scope,
source, attempt and boundary of each receipt before the runtime publishes a
candidate or accepts a cut. The lifecycle caller still owns retries, cleanup and
publication. Independent review of `e3864208` closed in `d3fbcbdf` after the
Load, rewind and Fork evidence repairs in `8c3396f0`. The exact prompt
call-site inventory passed in both Go variants after `403db5d7`. The combined
pin `448589ed` includes those repairs and passed both Go variants, spec checks
and the build, as recorded in the [handoff](../features/HANDOFF.md).

## Implemented slices and acceptance coverage

1. **Characterize first (R139, R145).** Enumerate adapters through
   `backend.Types()`. Record reviewed expectations from pinned schemas, producer frames
   and existing callers. Pair older fixtures with current release inputs (Claude ACP
   0.115.1 and Codex ACP 2.13.0 at design time). Check source-bound Antigravity redaction
   in live events, history and logs. Include unsupported operations, missing negotiation
   and stale or mismatched evidence.
2. **Interpret prompts (R140).** Extend `TestQuotaSameIDRevisionResultDoesNotOverrideNewerUpdate`
   with the error case. Compare chat, activation, check and sidecar against R140's table
   before moving one caller at a time. Exercise both evidence orders, RPC conflicts,
   clean recovery, queued command and accepted Cancel. Retain `TestResolveTurnOutcome`,
   `TestTurnOutcomeOwnsRawReasonClassification` and receipt and inline-mail coverage.
3. **Quota evidence (R141).** Migrate Claude and Codex refusal, reset and snapshot
   decisions separately. Compare observed time, conflicting evidence, model applicability,
   routing isolation, stale views and read counts. Exercise FS-01.A23/A31/A37/A39/A41
   and FS-09.A52. Keep schedule and admission policy outside this change.
4. **Startup (R142).** Integrate with the shared TS-01.R57–R58 opener once available.
   Compare New, Load and Fork frames, stage errors, config read-back, failed load without
   fresh fallback, replay suppression and switch rollback under FS-01.A7–A9/A35 and
   FS-09.A2–A4/A48. Coordinate edits to shared runtime paths with the opener and
   arbitration owners. Keep one integration owner per overlapping slice.
5. **Isolated execution (R143).** Migrate checks, then sidecars. Verify same-scope checks,
   title and disposal confirmation, tool refusal, timeout, cleanup retry for the exact
   session, native-to-fresh fallback and stale origin. Assert no parent turn, wake, mail,
   transcript or registration effects. Keep FS-01.A34 and FS-24.A1–A2 live evidence separate.
6. **History (R144).** Exercise head and earlier fork, first Edit, rewind refusal,
   ambiguous reply and restart read-back under FS-01.A43/A45–A46. Include withdrawn
   qualification, stale cursor and failed head. Preserve private allocation and disposal proof.
7. **Desktop eligibility (R144, independently after characterization).** Compare Go
   catalog and admission cases with the pure desktop lookup. Cover FS-09.A30–A31,
   missing support versus known refusal, saved/default driver, two items of one type,
   and permitted target with failed source restoration. Hand the evidence to
   [the desktop interaction slice](conversation-frontend-architecture.md) under TS-08.R193.

Apply R145 in each slice. Remove superseded branches while keeping caller integration
coverage. Keep TS-01.R42 as the only chat outcome authority. Use fixture portions of
FS-09.A61–A63/A65 without enabling Antigravity routes. A parity discrepancy needs separate
review before migrating that case. No fake-provider pass substitutes for live acceptance.
