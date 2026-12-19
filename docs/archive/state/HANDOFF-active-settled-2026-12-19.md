# Chuck — settled Active change entries, archived 2026-12-19

These entries passed their independent fix checks and were moved out of the live handoff's
**Active change** to keep its session-start slice within budget. They are history, not a queue.

- **Fixed (2026-12-12).** ARCH-POST028-3/-7/-9 passed the independent fix check.
  Fresh formulation discarded a reply after a revision changed during inference. Native
  formulation discarded an already-returned reply after the revision changed during disposal.
  Ordinary parent appends still allowed fresh fallback from the original prefix. A sources-only
  capture's Retry used the original and added file snapshots with explicit per-source clipping.
  Resolve after the durable claim prevented worker registration, retrieval, and session creation.
  These checks used fake ACP and the real server and store. The installed-provider evidence
  limits are recorded in the [architecture review](../archive/reviews/architecture/v0.28.0-next-evidence.md).
- **Fixed (2026-12-12, `c211360d`).** ARCH-POST028-15: the phone composer's IME flag now
  clears when its textarea is replaced or unmounted, so picks work after a pane switch or
  Stop/Resume. Evidence is jsdom only; physical keyboard acceptance stays with SKILL-PICK-IME-1.
- **Fixed (2026-12-13, `72e5bb11`).** ARCH-POST028-19 passed independent review, focused
  reader checks and the tagged race check. Paired tracked-file reads and revision probes use
  the directory descriptor that was checked for project ownership. The directory-rotation
  regression verifies that an in-flight read keeps the admitted contents and revision.
- **Fixed (2026-12-12, `e4991520`).** ARCH-POST028-14 and -21: fresh managed Codex
  sessions share additive instruction delivery across Start and Resume. A missing advertisement
  refuses before session creation. Isolated ACP writes honor the attempt deadline, and cleanup
  reaps a stalled adapter process while preserving owed session disposal. Evidence covers the
  fake-ACP wire, OS pipes and server formulation admission. Packaged Codex acceptance remains owed.
- **Fixed (2026-12-12, `c28e24ae`).** ARCH-POST028-20 passed the independent fix check.
  While a rewind awaits chat read-back or its committed completion, Resume refuses other
  interfaces and switch runtime refuses, before any launch or identity write. Evidence is fake
  ACP only; see the [architecture review](../archive/reviews/architecture/v0.28.0-next-evidence.md).
- **Fixed (2026-12-12, `6c9aa643`).** ARCH-POST028-8 passed the independent fix check.
  Sources store the chat's conversation revision and a file's workspace-qualified path. Live and
  archived readers reveal a passage only after the shared server check finds the whole saved
  range active. A partly superseded passage shows its saved excerpt, even when its first event
  survives. Evidence is fake transcript and MSW only; see the
  [architecture review](../archive/reviews/architecture/v0.28.0-next-evidence.md).
- **Fixed (2026-12-12, `abb7ffcd`).** ARCH-POST028-4/-5/-6 passed the independent fix check.
  Revisit admission rechecks revisions in the receipt transaction, and the original request replays
  its receipt after later changes. Conflicts refresh the composer's revisions. Source recovery
  follows input moved by assignment handoff through the shared chat-input classifier. Capture
  keeps its chosen target and never falls back to create (TS-16.R6/R11). Evidence is fake-ACP and
  MSW only; see the [architecture review](../archive/reviews/architecture/v0.28.0-next-evidence.md).
- **Fixed (2026-12-11).** SIDECAR-RESTART-SCRATCH-1 passed the independent fix check. Each
  attempt's scratch directory is `chuck-sidecar-<home tag>-*`. Before the follow-up worker
  starts, startup removes this home's tagged directories, leaving others' and symlinks alone
  (TS-15 §5). Known limits: untagged directories from before the fix need manual removal, and
  `chuck-quota-check-*`/`chuck-quota-cleanup-*` scratch still leaks on a hard crash. The live
  hard-crash recheck passed on both providers in disposable homes on `6028d8d3`. Authorized
  project-material reads remain planned.
