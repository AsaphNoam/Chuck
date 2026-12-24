# Connect native Antigravity configuration

**State:** Fixture implementation complete in `fc4546fd..d23704cf` after independent design
clearance `fc4546fd`. [Implementation findings AGY-FEDERATION-1 through -6](../archive/state/HANDOFF-through-2026-12-25.md#antigravity-configuration-implementation-review)
are closed in `e06294c6`. Production bound execution still requires signed-in FS-09.A66 evidence.

**Why:** Complete the operator-requested Antigravity expansion.

**Relevant requirements:** [FS-09.R98/A66](../specs/features/FS-09-backends.md#expanded-antigravity-support),
[FS-08.R38–R42/A15](../specs/features/FS-08-federation.md), FS-04.R49, FS-09.R87–R88,
[TS-04.R136](../specs/tech/TS-04-integration-protocols.md#antigravity-integration-by-operation),
[TS-07.R20–R24](../specs/tech/TS-07-federation.md), TS-02.R53, TS-03.R22.
INV §§1–9, 11–12, 14–17, 20, 22–24.

## Outcome

A person can inspect a scoped preview, then explicitly connect native Antigravity setup in
Settings or optional onboarding. They can refresh, apply or reset a supported model override, and
unlink. Reports distinguish configured, overridden, confirmed, skipped and stale state. Personal
sign-in remains provider-owned, and plain opt-in chat continues to work with no binding.
In desktop New Agent, a bound chat backend offers **Use connected configuration** alongside
deliberate catalog choices. Applying or clearing the model override controls the next connected
Launch. Re-approving the source is a separate Preview and Connect action.

## Included work

Implement the bounded reader, source-only binding and owned refresh in the existing configuration
manager and API. Add the separate Preview and Connect actions to the current Settings/onboarding
controls. Use existing execution composition and ACP start/teardown for bound child admission and
model readback. Model catalog import, effort overrides and new permissions are outside this unit.

For INV §6, the affected execution seam is the existing Antigravity ACP chat lifecycle. Use its
session row and archive, shared LaunchSpec, ACP output drain for detached viewers, scoped messaging
and turn boundaries, status/reconciliation, capability projection, and generation-scoped teardown.
Exercise those contracts through the bound start, including Stop and abrupt exit. The reader does
not register a runtime or hook, and terminal execution has its own gate.

## Dependencies

After design verification, fixtures can use a manually configured Antigravity entry. Live bound
execution depends on the applicable [signed-in FS-09.A66 receipt](../features/ACCEPTANCE-GATES.md#antigravity-configuration-activation).
Precedence and scope require evidence for the selected ACP route. The provider references identify
candidate discovery and trust behavior. [Customization discovery](https://antigravity.google/docs/customization-discovery/?tab=cli) ·
[Workspace trust](https://antigravity.google/docs/workspace-trust/) ·
[Settings](https://antigravity.google/docs/settings/)

## Lifecycle transitions

| Event and current state | Next state and owner | Observable result |
|---|---|---|
| Open, discover, or skip | Current manifest stays authoritative | Discovery metadata only and no inventory. |
| Explicit preview | Current manifest plus expiring in-memory consent for one catalog item incarnation and binding revision | Scoped report and Connect action. Cancel or restart discards pending consent without binding. |
| Confirm preview with invalid target, stale inputs, expired token, or failed write | Previous manifest and generations survive | Typed refusal. Changed inputs or expired consent require a new preview. A transient write failure is retryable while consent remains valid. |
| Catalog deletion or provider retarget with a held preview, including for an unbound item | Catalog lock retires the target incarnation. Recreation gets a fresh incarnation. | Old consent refuses even when ID and provider match again. The replacement requires its own preview. |
| Connect commits, including identical-source re-approval | Manifest owns a new binding revision and source approval identity | One source-only bind. Any existing override is preserved. A lost response can be reconciled by reading current binding status. Prior frozen approval requires explicit refresh. |
| Apply or Reset commits against the current binding revision | Manifest owns a new binding revision with the same source approval, including after restart | The next connected Launch uses the updated override or native inheritance. Ordinary Resume keeps its frozen model and setup if still valid. |
| Override edit is stale, invalid or fails to commit | Current manifest, approval and refresh owner survive | Typed refusal. A stale editor reloads the current binding before retrying. |
| First owned resolve fails after commit or restart | Manifest binding with stale health and no effective view | Repair and refresh, or unlink. Dependent start is blocked. |
| Current resolve succeeds or fails | Current binding owns new health and result | Publish changed allowed fields. On failure, mark any last-known-good display stale. |
| Resolve canceled, timed out, or superseded | Current owner survives | Canceled or superseded results cannot publish. An owned timeout gives typed incomplete health. |
| Unlink/rebind/prune commits while resolve or start is pending | Manifest owns removal or replacement and retires old claims | Drop old watch/cache/UI state. Refuse an unconfirmed candidate under revoked authority. Running sessions retain their frozen contract. |
| Bound start or ordinary continuation fails admission or readback | Original conversation and contract survive | Fail before registration/teardown when preflight proof is missing. Reap a failed candidate, roll back Switch if needed and dispatch no turn to it. |
| Binding changes after desktop New Agent displays a bound model choice | Current manifest remains authoritative | The stale selection refuses with reload guidance. The form keeps unrelated input for retry. |
| Refresh Resume succeeds at the saved cwd | Session owns the newly confirmed contract | The current binding or explicitly selected catalog path supplies the newly confirmed provenance. |
| Stop, cancellation or abrupt exit during startup | Existing launch generation owns cleanup and retains recoverable history | Fence the candidate's late replies and keep the last admitted contract. |

## How we will know it works

Use disposable fixture trees, deterministic read and lifecycle barriers, and fake ACP. Capture
attempted file opens, actual child inputs and ACP messages, state commits and emitted events.

| Finding | Fixture evidence |
|---|---|
| AGY-FEDERATION-DESIGN-1 | Use distinct personal and trusted workspace sentinel values for a supported precedence case and verify the predicted scope and the fake child's readback. Include a catalog alias for a concrete provider ID, explicit selection beating an override, override-only, unset/reset and unbound catalog cases. Check inherited `session/new` and `session/load` omit the selection and require a current model report. Simulate missing/mismatched readback and a native load reverting to a different default. Ordinary Resume and same-identity Switch preserve the frozen selection despite changed catalog/override. A refreshed Resume uses current authority at frozen cwd after the project path changes. Replace the binary at the same path, change setup selectors in the child environment, cwd, trust and effective setup; verify refusal before registration or Switch teardown for missing preflight proof and cleanup with no first turn for late failures. An untrusted/unknown project is unapplied, and unknown child behavior blocks admission. A reserved MCP collision refuses with `source_conflict` and no shadow registration. |
| AGY-FEDERATION-DESIGN-2 | User-only operations make no project reads. Preview in project A and start in B. Inspect the persisted roots and read trace to prove B reads no A entries. Swap a root or component and replace a file between enumeration and open/read. Add an escaping link, a FIFO, a directory where a file is expected, and a multiply linked input. Verify no external payload or non-regular content is read. Exercise malformed, removed and oversized files, deep and large inventories, byte and concurrency limits and deadline/cancel. Try unsupported manifests, repository ancestors outside the approved root and additional discovery via `--add-dir`. Record the typed reason and verify no incomplete proof enters a launch. |
| AGY-FEDERATION-DESIGN-3 | Discovery, opening onboarding, Skip and canceled preview cause no connection and no unauthorized read. After explicit Preview display scope and wait for Connect. Try a wrong, draft or replaced backend, a wrong provider, a spent/expired token, competing confirms, and a canceled or failed commit. Check that a wrong target spends no valid consent. Change content, add a previously absent file, move the project, change trust and unlink/rebind before confirm. Require a new preview. Inspect manifest, catalog and publication across write failure and lost response. Source-only bind adds no models, toggles no model sync, and reports no import result. |
| AGY-FEDERATION-DESIGN-4 | Hold manual and watcher refreshes with both success and failure results, then unlink, replace with identical or different binding, or complete a newer refresh in the same scope. Release the old work and assert no stale changes to health, effective view, watches, cache, SSE or panel. Fail first resolution after bind and restart, then recover by refresh or unlink. Race held launch resolution with revoke and verify that subsequent starts use current authority while admitted running sessions retain their contract. |
| AGY-FEDERATION-DESIGN-5 | Place inert sentinels in auth files, environment values, MCP headers and endpoints, unknown keys, hook bodies and parse/provider error text. Assert absence from successful and failed local responses, denied phone responses, permitted paired-phone projections, SSE, caches, session snapshots and logs. Verify safe field/scope, unsupported and stale reasons, preserved phone authorization, and that unavailable override fields are neither rendered nor accepted as launch input. |

Assert native fixture files are byte-for-byte unchanged by Chuck's source operations. The provider
qualification operator separately records actual scope/precedence, effective model readback and
native setup file preservation, including any startup normalization, for packaged installed
Launch and Resume with inherited and overridden choices. Fake ACP and CLI help qualify no live
operation.

### Residual finding regression evidence

- **AGY-FEDERATION-DESIGN-1:** Drive the normal desktop New Agent flow after Connect, Apply and
  Reset. Use distinct provider IDs for the catalog default, saved override and model named by
  the native label. Inspect the actual desktop request and fake ACP traffic. The connected
  choice omits `model`, a deliberate selection of the default sends its catalog key, and
  returning to connected restores omission. Assert the same-session effective ID in each case
  and ensure a catalog refetch does not replace the operator's choice. Race unlink or rebind
  with submit and verify stale refusal and retained form input. In native settings, use a label
  distinct from both the catalog alias and provider ID. Exercise a unique available mapping,
  absent and empty settings, an ambiguous label, an unavailable label with fallback, and a
  qualified label whose fresh model report disagrees. Only the unset cases accept an otherwise
  unmatched fresh default. Check bounded repair detail and no first turn on refusal.
- **AGY-FEDERATION-DESIGN-3:** Capture distinct Settings Apply/Reset and Connect request bodies.
  Freeze a stopped session, Apply then restart and test ordinary Resume. Repeat after Reset.
  Inspect the persisted manifest for an unchanged approval identity and new revisions. Re-approve
  identical source, restart and verify ordinary Resume requires **Resume with latest setup**.
  Hold a preview for a saved unbound target across deletion and recreation with the same ID and
  type. Exercise whole-catalog replacement and item creation, and race a held preview read with
  replacement before token issuance. Assert typed refusal, no binding or publication for the
  replacement, and success after a fresh Preview and Connect. Race two edits with the same
  revision and a held Connect against an override commit, and inject a failed override write to
  prove the old revision, approval and view survive.
