# Chuck specifications — the source of truth

Chuck is developed **spec-driven**: two sets of specifications govern the product, and code,
tests, plans, and documentation trace back to them. When a spec and the code disagree, that is a
defect in one of them — a review names which, and the fix lands as a code change or specification update.
Nothing ships "because the code already does it."

- **Feature specs** (`features/FS-nn-*.md`) — product behavior: what the user and the API client
  observe. Requirements, states, edge cases, acceptance criteria.
- **Technical specs** (`tech/TS-nn-*.md`) — architecture: system boundaries, data models,
  protocols, internal contracts, implementation constraints.
- **[`../features/INVARIANTS.md`](../features/INVARIANTS.md)** — part of the technical spec set
  (cited as `INV §n`): the paid-for bug-class catalog. Its rules are binding constraints, exactly
  like a TS requirement.

Everything else is **not** spec: [`HANDOFF.md`](../features/HANDOFF.md) is live state,
[`BRIEFS.md`](../features/BRIEFS.md) is retained response history, plans are disposable sequencing,
review-run reports are records, and [`../archive/`](../archive/) is history. The protocol that
operates on all of this is [`AGENT-WORKFLOW.md`](../features/AGENT-WORKFLOW.md).

---

## Spec index

### Feature specs

| ID | Spec | Status | Covers |
|----|------|--------|--------|
| FS-00 | [features/FS-00-product-overview.md](features/FS-00-product-overview.md) | Current | Product summary, goals/non-goals, core concepts, orchestration planes, glossary |
| FS-01 | [features/FS-01-agent-lifecycle.md](features/FS-01-agent-lifecycle.md) | Partial | Launch, stop, cancel, resume, clone, rename, switch runtime, crash handling, identity, wake on message, quota reset recovery with quiet isolated checks, current-conversation last-message Edit and hover Copy/Fork icons; in-place rewind Edit and cursor Fork from here |
| FS-02 | [features/FS-02-dashboard.md](features/FS-02-dashboard.md) | Current | Card grid, live status, layout/density, task groups, notifications, project creation and Think Tank cards; group selection, launch, drag and project Stop/Archive; project-scoped group choices, direct entry and per-project collapse; running-background-work count |
| FS-03 | [features/FS-03-chat.md](features/FS-03-chat.md) | Partial | Streaming chat, tools/diffs, permissions, runtime picker, file/skill mentions, drafts, queued follow-up, steering, image display, file attachments, breadcrumb sibling-agent switching and resizable/focused file reader with saved file-viewer tabs; settled file refresh and desktop editing with draft recovery; running-task indicator and one-line tool summaries; shared-file `@` suggestions and transcript links; agent questions |
| FS-04 | [features/FS-04-configuration-onboarding.md](features/FS-04-configuration-onboarding.md) | Partial | Roles/projects/backends CRUD, settings/onboarding, seed-prompt migration, No persona defaults, persona awareness, quota auto-continuation settings, and planned first-chat setup |
| FS-05 | [features/FS-05-archive-tracking.md](features/FS-05-archive-tracking.md) | Current | Session archive, search, resume, tracking and Think Tank discovery; interruption-safe offline reindex preservation; SQLite project chat search, partial words and matching-passage navigation |
| FS-06 | [features/FS-06-coordination.md](features/FS-06-coordination.md) | Partial | Agent mail with waking/deferred delivery and expandable mail in agent activity; planned direct peer transcript reads and human-approved peer Stop |
| FS-07 | [features/FS-07-terminal.md](features/FS-07-terminal.md) | Partial | Terminal interface, drivers (xterm/tmux/iTerm2), terminal-agent boundaries |
| FS-08 | [features/FS-08-federation.md](features/FS-08-federation.md) | Partial | Claude/Codex configuration federation: sources, binding modes, effective view |
| FS-09 | [features/FS-09-backends.md](features/FS-09-backends.md) | Partial | Backend/model catalog, credential checks, capability matrix and installed-default/explicit-bundle provider selection |
| FS-10 | [features/FS-10-macos-installation.md](features/FS-10-macos-installation.md) | Partial | macOS installation, guided provider setup, application updates/rollback and installed-versus-bundled update ownership |
| FS-11 | [features/FS-11-project-resources.md](features/FS-11-project-resources.md) | Current | Chuck-owned shared resources outside repositories, with a desktop Files browser: newest-first list, name/path and type filters, preview, CSV tables and Finder |
| FS-12 | [features/FS-12-application-interface.md](features/FS-12-application-interface.md) | Current | Core, Sky & Grove and Studio share creative-workspace composition, polish, chat link/table/tab cleanup and breadcrumb sibling-agent mini cards |
| FS-13 | [features/FS-13-annotate-assign.md](features/FS-13-annotate-assign.md) | Partial | Annotate and assign: select diff lines/transcript events/files, instruct, route to an agent or new task; Think Tank room sources; planned phone transcript/file capture and batch parity, optional source recording and New agent naming |
| FS-14 | [features/FS-14-configurable-pipelines.md](features/FS-14-configurable-pipelines.md) | Partial | Goal-led execution, durable stage tasks, managed coordinators, Think Tank stages and run-owned worktrees; planned simpler configuration |
| FS-15 | [features/FS-15-context-links.md](features/FS-15-context-links.md) | Current | Target-neutral context references, grants and bounded retrieval; independent peer transcript access |
| FS-16 | [features/FS-16-dependent-work.md](features/FS-16-dependent-work.md) | Partial | Durable tasks, armed starts, lineage, scoped repair, descendant collapse, room-backed stage tasks, clock-time starts, recurring schedules and inline assignment delivery |
| FS-17 | [features/FS-17-agent-tool-results.md](features/FS-17-agent-tool-results.md) | Partial | Agent-facing action contract: shipped MCP retry/result behavior and planned direct command delivery |
| FS-18 | [features/FS-18-agent-facing-knowledge.md](features/FS-18-agent-facing-knowledge.md) | Partial | Shared operating skill, progressive references, exact prompt migration, concise task guidance and job-based reference split, lean personas with standing context and native-prompt preservation |
| FS-19 | [features/FS-19-worktree-projects.md](features/FS-19-worktree-projects.md) | Current | Worktree projects and conservative checkout recovery/cleanup; run-owned checkouts within the original project |
| FS-20 | [features/FS-20-mobile-remote-control.md](features/FS-20-mobile-remote-control.md) | Partial | Mobile remote control: tailnet-only reachability, desktop-initiated phone pairing, phone web app, attention notifications, keep-awake, annotation parity and saved tracked-file tabs; agent questions |
| FS-21 | [features/FS-21-think-tanks.md](features/FS-21-think-tanks.md) | Partial | Independent agent deliberation, durable room history and saved source-qualified file tabs; titled cards, normal chat composition, shared mentions, parallel openings, live ceilings, judge-chat results, deployment grouping and pipeline-owned rooms; editable setup templates and participant-specific instructions |
| FS-22 | [features/FS-22-operator-cli.md](features/FS-22-operator-cli.md) | Current | Full nonvisual operator CLI parity, composable input/output, explicit consent and transcript recovery, last-message Edit and status commands; agent-question commands |
| FS-23 | [features/FS-23-follow-ups.md](features/FS-23-follow-ups.md) | Partial | Project follow-ups: retained storage, scoped service, CLI and agent tools, contextual formulation, desktop capture, views and receipt-owned revisit; retained-collection discovery |
| FS-24 | [features/FS-24-contextual-sidecars.md](features/FS-24-contextual-sidecars.md) | Partial | Bounded Chuck-initiated operations using an originating conversation's context: native Claude and Codex forks, same-model fresh route and read-only retrieval; planned provenance revalidation and warm-chat acceptance |

### Technical specs

| ID | Spec | Status | Covers |
|----|------|--------|--------|
| TS-01 | [tech/TS-01-architecture.md](tech/TS-01-architecture.md) | Partial | Process model, package boundaries, runtime abstraction, source-of-truth rules, planned direct action gateway, typed turn outcome, shared resume start and single-owner turn state; planned single turn start, status composition, admission decision, agent start; same-agent Edit transition |
| TS-02 | [tech/TS-02-data-persistence.md](tech/TS-02-data-persistence.md) | Current | SQLite schema, activations, context grants, transcripts, FTS, attachments, search passage provenance and interruption-safe offline reindex, retained conversation revisions and process-lifetime peer Stop approvals; agent-question records; turn cursors and rewind edit phase |
| TS-03 | [tech/TS-03-http-api.md](tech/TS-03-http-api.md) | Partial | REST, SSE, errors, attachments, private actions, authorized file probes, conditional local file saves and scoped project-search/excerpt reads; message affordances and current-conversation Edit; shared-file search results; planned host peer-Stop permission decisions; agent questions |
| TS-04 | [tech/TS-04-integration-protocols.md](tech/TS-04-integration-protocols.md) | Partial | ACP, images, hooks, MCP, PTY/WebSocket and CLI tolerance; display-only mail detail, complete-turn context preparation for Edit; native rewind Edit, turn cursors and cursor fork; planned peer reads and host-gated Stop; agent questions |
| TS-05 | [tech/TS-05-security.md](tech/TS-05-security.md) | Partial | Loopback/tokens, context authorization, attachments, images and bounded local owned-file editing authority; planned broad peer reads and human-approved tool control |
| TS-06 | [tech/TS-06-build-test.md](tech/TS-06-build-test.md) | Partial | Build tags, release runtime, action-client packaging, install, test strategy & conventions |
| TS-07 | [tech/TS-07-federation.md](tech/TS-07-federation.md) | Partial | Native configuration authority, resolvers, consent, freshness, redaction, launch freezing |
| TS-08 | [tech/TS-08-frontend-presentation.md](tech/TS-08-frontend-presentation.md) | Current | Presentation contracts, built-in skins, shared layout/control polish, turn activity, mobile companion overhaul, attachment drafts/thumbnails/image modal and breadcrumb sibling-agent switching, compact Think Tank chat navigation and resizable/focused file reader, project-scoped controls, persistent file-viewer tabs, running-task indicator and tool-line summaries; settled refresh, source editing and recoverable browser drafts; project search, source-aware transcript reveal, desktop composer editing and expandable mail detail; message hover actions, inline Edit and the subscription quota view; request-id echo reconciliation and shared desktop/phone input delivery; first-chat and provider repair flow, phone command suggestions, inline skill names and phone launch runtime cycling; shared-file picks and transcript mentions; agent questions |
| TS-09 | [tech/TS-09-pipeline-control-plane.md](tech/TS-09-pipeline-control-plane.md) | Partial | Task-backed pipelines, rooms, frozen guidance and run workspace binding; planned goal-led owner decisions, chronological visits and unattended recovery |
| TS-10 | [tech/TS-10-work-dependency-control-plane.md](tech/TS-10-work-dependency-control-plane.md) | Partial | Durable task lineage, scoped work management, same-task wait/continuation, managed room targets, quota-reset continuation, bounded isolated quota checks, provider-error recovery-time extraction, time arms and recurring schedules; planned inline assignment preparation and confirmation |
| TS-11 | [tech/TS-11-agent-knowledge-delivery.md](tech/TS-11-agent-knowledge-delivery.md) | Partial | Embedded operating knowledge, conditional skill delivery, shared standing context and lean personas, No persona selection and frozen awareness opt-out; planned task-guidance consolidation, worker/coordination references, direct-action discovery and provider guidance evidence |
| TS-12 | [tech/TS-12-worktree-lifecycle.md](tech/TS-12-worktree-lifecycle.md) | Current | Git execution boundary, project ownership/recovery and consented deletion; run workspace ownership, recursive launch binding and independent retained-checkout management |
| TS-13 | [tech/TS-13-remote-control.md](tech/TS-13-remote-control.md) | Partial | Embedded Tailscale node, tailnet guard and allowlist, pairing, Web Push, keep-awake, phone dashboard, agent management and guarded attachment transport; planned foreground heartbeat recovery; agent questions |
| TS-14 | [tech/TS-14-think-tank-control-plane.md](tech/TS-14-think-tank-control-plane.md) | Partial | Canonical SQLite rooms, explicit publication and retained activity; opening concurrency, ceiling/mention contracts, agent-owned synthesis projections, titled deployment and pipeline closure fencing; portable template storage and participant instruction delivery |
| TS-15 | [tech/TS-15-contextual-sidecars.md](tech/TS-15-contextual-sidecars.md) | Partial | Isolated contextual execution, Claude and Codex native routes with fresh fallback, attempt-scoped read-only retrieval, private results and disposal; planned revision folding and provenance revalidation |
| TS-16 | [tech/TS-16-follow-ups.md](tech/TS-16-follow-ups.md) | Partial | Follow-up storage, project access, source navigation, capture, bounded revisit delivery and retained-collection discovery |
| INV | [../features/INVARIANTS.md](../features/INVARIANTS.md) | Current | Bug-class constraint catalog (path kept stable for hooks/history) |

Related, non-spec: [`../ideas.md`](../ideas.md) (new ideas and known things to improve — not
specifications),
[`../architecture-decisions.md`](../architecture-decisions.md) (ADR-style rationale behind TS-01;
decisions D1–D5), [`../../architecture-flow.md`](../../architecture-flow.md) (orientation
diagrams — descriptive, not authoritative; TS-01 wins on conflict).

---

## Capability groups

The FS index above is the catalog of authoritative product capability groups, not an informal
roadmap. A **Current** spec contains only shipped behavior (plus explicit deviations); a **Partial**
spec contains shipped or approved behavior with every unshipped requirement tagged `(planned)`.
Potential work that has not reached an FS/TS update belongs only in `docs/ideas.md`.

| Capability group | Relevant feature specs | Delivery state |
|---|---|---|
| Core agent operation | FS-00 product concepts; FS-01 lifecycle; FS-02 dashboard; FS-03 chat | Shipped |
| Configuration and providers | FS-04 configuration/onboarding; FS-09 backends; FS-10 installation | Shipped core; first-chat setup planned |
| Durable supervision | FS-05 archive/tracking; FS-06 coordination; FS-13 annotations | Shipped, including waking/deferred bounded inline mail |
| Configurable pipelines | FS-14 templates, task-backed ordered runs, recovery, and supervision | Shipped; run detail browser acceptance pending |
| Dependent work | FS-16 durable tasks, prerequisite arms, host-started work, task context | Shipped |
| Extension boundaries | FS-07 terminal; FS-08 federation | Shipped core with explicitly tagged planned work; Partial |
| Agent-facing contracts and knowledge | FS-17 tool result contract; FS-18 operator knowledge | Tool results and shared operator knowledge shipped |
| Isolated parallel work | FS-19 worktree projects (fork, disposable checkout, consented cleanup) | Shipped |

---

## Requirement IDs and anchors

Inside a spec, every independently citable normative statement gets a stable ID. State/data-flow
sections may explain consequences of those IDs, but must not introduce a new obligation without one:

- **`R<n>`** — a requirement ("the system does X"). Cite as `FS-05.R3` / `TS-03.R10`.
- **`A<n>`** — an acceptance criterion (an observable check that proves a slice works). Cite as
  `FS-05.A2`. Each A-item names how it is verified: a test, a usability journey (`J<n>` from
  [`USABILITY-REVIEW.md`](../features/USABILITY-REVIEW.md)), or a manual gate.
- IDs are **append-only**. Never renumber. A dropped item stays in place as
  `R7 — retired <date>: <one line why>` so old citations still resolve.
- Do not silently change an ID's meaning. Clarifications may edit in place; a semantic replacement
  retires/supersedes the old item and appends a new one.
- Invariant classes are cited as `INV §4` and are binding on every spec.

## Spec statuses

Each spec declares one status in its header:

- **Current** — describes shipped behavior; deviations are explicitly listed in its
  "Deviations & open decisions" section.
- **Partial** — some sections describe planned-but-unshipped behavior; those items are tagged
  `(planned)` inline.
- **Draft** — not yet authoritative; being written or overhauled.

A `(planned)` tag or an entry in "Deviations & open decisions" is the only legitimate way for a
spec to differ from shipped code. An unexplained mismatch is a defect.

---

## Templates

### Feature spec

```md
# FS-nn — <Title>

**Status:** Current | Partial | Draft
**Code:** <primary packages/dirs> · **Journeys:** <J-ids or —>
**Absorbed:** <archived docs this spec replaced>

## 1. Purpose
## 2. Behavior            <numbered R-items; user/API-observable only>
## 3. States & transitions
## 4. Edge cases & errors <numbered R-items continue>
## 5. Acceptance criteria <numbered A-items; each names its verification>
## 6. Deviations & open decisions
## 7. Traceability        <key regression tests, load-bearing code anchors>
```

### Technical spec

```md
# TS-nn — <Title>

**Status:** Current | Partial | Draft
**Code:** <primary packages/dirs>
**Absorbed:** <archived docs this spec replaced>

## 1. Scope
## 2. Design & constraints   <numbered R-items; binding decisions with one-line rationale>
## 3. Interfaces & data shapes
## 4. Invariants             <which INV classes govern this area, plus local invariants as R-items>
## 5. Deviations & open decisions
## 6. Traceability
```

Keep specs lean: normative statements, shapes, and constraints — not tutorials, not history
(history lives in git and `docs/archive/`), not task lists (plans are separate and disposable).

---

## Idea intake & promotion

[`../ideas.md`](../ideas.md) is the home for a new idea before it has a relevant specification. It
separates raw ideas, ideas being defined, and known things to improve. It is deliberately outside
`docs/specs/` so a future idea cannot be mistaken for a product requirement.

[`../ready-changes/`](../ready-changes/README.md) is the home for specified work that is approved to
start but has not started. Each change file links to its relevant FS/TS/INV requirements and
acceptance evidence. `HANDOFF.md` is not a waiting list: it tracks only a change already in progress.
Agents do not choose future work on their own.

---

## Lifecycle — how a change flows through the specs

1. **Capture, define, and prepare.** Record a new idea in `docs/ideas.md`. Defining it drafts the
   needed FS/TS updates. Once the updates and acceptance criteria are adequate and implementation is
   wanted, create a change file in `docs/ready-changes/`. An agent does not decide which future work
   matters most.
2. **Update the specification first.** Any change to user-visible behavior or to an architectural rule
   starts by editing the relevant spec: add/modify R/A items (tag `(planned)` until shipped).
   If no spec covers the area, create or extend one. Pure bug fixes that restore specified behavior
   need no update. If the right update needs a product call, ask the user rather than silently deciding it.
3. **Plan.** Derive an implementation plan from the updates: the checklist in `HANDOFF.md`'s active
   work detail for small changes, or `docs/plans/<change>.md` for large ones. Plans are
   sequencing, not truth — delete the plan file (git keeps it) when the work completes.
4. **Implement and verify.** Follow the workflow's required checks. Tests that pin an acceptance criterion cite it
   (`// FS-05.A2` / `# FS-05.A2`). Commits that implement or change spec'd behavior name the IDs
   in the subject or a `Spec:` trailer.
5. **Ship the spec with the code.** In the completed change, flip `(planned)` tags,
   update the spec's Traceability section, and keep status honest. Do not call work complete with a stale specification.
6. **Review both directions.** Reviews check the diff against the relevant spec (does the code do
   what the spec says?) *and* the spec against the diff (did behavior ship that no spec covers, or
   that contradicts one?). Either mismatch is a finding.
7. **Keep decisions in one place.** Shipped behavior is described immediately in the relevant
   spec, even when a reversal is awaiting human direction. `HANDOFF.md` carries only the pending
   question and links to that requirement. When resolved, update/promote/retire the spec item and remove
   the question from live state.

## Maintenance duties by role

- **design-feature:** owns steps 1–2 for a new feature and creates its ready-change file. It works
  with the human, writes planned FS/TS requirements, and does not change product code.
- **work (build):** owns steps 3–5 for a ready change. Reads the relevant specs *before* the code.
- **review:** performs step 6. May record missing or incorrect specification coverage; does not edit specs itself
  (spec edits are fix/build work).
- **fix:** when a validated fix changes behavior (not just restores it), updates the
  relevant spec in the same completed change.
- **usability-review:** exercises journeys against feature-spec acceptance criteria; a mismatch
  between observed behavior and an A-item is a finding tagged with that ID.
- **investigate-bug:** turns a field bug report into a diagnosed finding for fix, classified against
  the governing FS/TS/INV items; edits no product code or specs beyond a skipped reproduction test.
- **review-design:** reviews a waiting ready change before implementation for over-engineering,
  extension over new mechanism, and unverified assumptions; records findings and edits nothing.
- **design:** accompanies any role when UI work materially depends on visual judgment, and runs
  explicitly as `/design`; it does not select work or change the active role's edit authority.

## Lint

`scripts/check-specs.sh` (also `make check-specs`, wired into `make test`) verifies required H1 and
status metadata, status/planned-item consistency, required sections, unique local R/A IDs, exact
index membership and status, relative spec links, exact FS/TS citations in specs/source/tests/plans,
and common merge/tool artifacts. The post-edit hook runs its file-local checks on any spec edit.
