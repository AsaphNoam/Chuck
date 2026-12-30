# TS-08 — Frontend presentation architecture

**Status:** Partial
**Code:** `ui/src`, `ui/package.json`, `ui/vite.config.ts`
**Absorbed:** —

## 1. Scope

This specification defines how Chuck's confirmed core interface design is represented in the
React/Vite frontend and how that core remains distinct from future optional skins. It owns visual
tokens, cascade order, stylesheet/component boundaries, local visual assets, third-party renderer
styling, stable skin hooks, automated maintenance safeguards, and presentation verification.

It does not own feature state, API/SSE data, routes, persistence, or interaction behavior. R30–R36
own the presentation-side activation of the first bundled selectable skin; FS-04,
TS-02, and TS-03 own its preference and wire shape. External skin discovery/loading remains out of
scope. The selected architecture is layered plain CSS with a small presentation-only React
primitive seam; the rejected alternatives are recorded in §5.

## 2. Design & constraints

- **R1** — Presentation is a leaf dependency. Feature components own data, state,
  validation, mutations, Radix behavior, drag behavior, terminal lifecycle, and routing; visual
  primitives and styles may receive those states but may not fetch, persist, or reinterpret them.
- **R2** — The core interface is not implemented as an active/default skin. The
  production document has no skin id or skin provider, the core renders without optional skin code,
  and no skin preference is read or written in this change.
- **R3** — One `styles/index.css` declares and imports these cascade layers in fixed
  low-to-high precedence: `ad-reset`, `ad-tokens`, `ad-base`, `ad-components`, `ad-features`,
  `ad-integrations`, `ad-skins`. The production `ad-skins` layer is empty; declaring it reserves
  precedence without loading a skin. Feature code imports only `index.css` (plus third-party CSS
  whose import contract requires component scope).
- **R4** — Core styles are split by responsibility: foundation/reset and bundled fonts;
  raw and semantic visual values; shared component construction; per-feature composition; and
  explicit third-party adapters. A monolithic replacement `global.css` does not remain as a second
  authority after migration.
- **R5** — Visual values use an `--ad-` namespace and flow one way: raw core palette,
  type, spacing, radius, border, and shadow values → semantic surface/text/action/state values →
  component-local values. Feature styles do not introduce hard-coded colors, font families,
  shadows, radii, or spacing where a declared role applies.
- **R6** — A small `ui/src/components/ui/` layer centralizes only repeated presentation
  markup: button/icon-button variants, field frame, badge, page header, surface, and visually hidden
  label where already needed. Primitives preserve the underlying HTML element, forwarded props/ref,
  accessible name, Radix ownership, and event behavior. This is not a component-framework rewrite;
  one-off feature structure remains in its owning component.
- **R7** — Major shared/feature surfaces expose stable presentation hooks independent of
  implementation class names: `data-ui` names the component, `data-slot` names an intentional
  subpart, and existing or explicit `data-state`/`data-variant` values describe visual state. Hooks
  use product-native names such as `agent-card` and `tool-call`, never a core-design or future-skin
  concept.
- **R8** — `ui/src/presentation/contract.json` is the machine-readable public visual
  contract. It has a schema/version, lists skin-overridable semantic tokens, lists each public
  `data-ui` hook with allowed slots/states/variants, and identifies permitted decorative asset
  slots. Adding, renaming, or removing a public item updates the manifest, its contract tests, and
  TS-08; undocumented hooks are not supported.
- **R9** — Core CSS is complete without hook overrides. A future optional skin may use
  only the manifest's approved semantic values, hooks, and decorative slots from the higher
  `ad-skins` layer; it cannot be required for layout, hide required content/actions, or become a
  source of product copy/state. Skin loading, compatibility negotiation, and trust remain future
  work.
- **R10** — Fonts, icons, marks, and decorative assets required by the core are bundled
  into the Vite build from repository-owned files with recorded licenses. The dashboard makes no
  runtime request to a font, icon, image, stylesheet, or script content-delivery network.
- **R11** — Core typography uses locally bundled Instrument Sans variable font for
  display/text roles and IBM Plex Mono for technical roles, with their SIL Open Font License texts
  kept beside the assets. If implementation evidence makes either font unsuitable, changing it is a
  TS-08 visual-contract change rather than an inline component choice.
  Core shares four size roles across desktop and phone: compact actions and secondary metadata
  (0.75rem), menu labels (0.8125rem), reading text and ordinary form labels (0.875rem), and
  text entry (1rem). Headings and technical renderers retain size choices suited to their content.
  User-facing labels, status explanations, and prose excerpts use the text family. Technical
  identifiers, code, source excerpts, and compact metrics may use the mono family.
  A source caption uses the compact size on both desktop and phone. Use the text family for
  caption words such as “File” and “Event”, and reserve mono for the path, line range, or event
  number. Conversation excerpts and instructions use the reading role.
- **R12** — The core mark is one repository-owned SVG React component: a simple
  geometric Chuck mark plus text wordmark, using `currentColor` and no embedded raster/text
  payload. Its thrown piece uses `--ad-brand-accent`. Other repository-owned icons follow the same
  seam. Feature code owns visible text and accessible names, including the labels for icons.
- **R13** — Syntax highlighting, `react-diff-viewer-continued`, and xterm.js do not keep
  independent default palettes. Small adapter modules map the core semantic values into each
  library. The syntax adapter mixes low-contrast semantic accents with technical foreground for
  legibility against the code background (FS-12.R14). The terminal cursor and yellow/magenta ANSI
  colors use `--ad-brand-accent` for legibility against the technical background in Core.
  Canvas-backed integrations read computed custom properties through the shared
  `resolvePresentationColors` helper rather than duplicating literals in feature code.
- **R14** — Dynamic values that express real feature data remain inline and narrowly
  scoped: drag transforms, persisted grid columns/gap, context width, context-menu coordinates, and
  project RGB accents. They are listed in the presentation exception manifest, and the automated
  audit rejects any new inline presentational literal without a path, rule, and reason.
- **R15** — The redesign does not move Zustand/React Query ownership, change route
  composition, replace Radix behavior primitives, alter the terminal WebSocket, or modify API/SSE
  contracts. Existing feature tests remain behavioral regression gates.
- **R16** — Production continues to use the Vite output embedded by TS-06.R3. Core
  assets are content-hashed by Vite and included by `make embed`/`make dist`; source files under
  `ui/src` are the only hand-edited visual source.

### 2.1 Maintenance safeguards

- **R17** — Stylelint and a repository-owned dependency-light contract checker run as
  `npm run check:styles`. The shared UI build runs the same gate under the verification lock
  before compilation, so the UI completion build, CI, `make embed`, and `make dist` retain
  presentation validation. `npm test` runs Vitest, including focused
  file/case selections, without repeating style checks before the build. Tool versions are pinned
  in the UI lockfile.
- **R18** — Stylelint rejects invalid CSS, duplicate properties/selectors where unsafe,
  id selectors, unbounded specificity, `!important`, unknown custom properties, and rules outside
  the declared cascade layers. Narrow third-party exceptions live in the machine-readable exception
  manifest with a reason; blanket file or rule-family suppression is prohibited.
- **R19** — `ui/scripts/check-presentation-contract.mjs` checks both TSX and CSS and
  fails on: a literal class without a selector (INV §13); a referenced `--ad-` value without one
  definition; an unused public token; raw color/font/shadow/radius/spacing values outside their
  allowed source; an inline visual literal outside R14; a `data-ui`/slot/state not present in the
  contract; a manifest entry with no implementation; core CSS dependent on `[data-skin]`; or a skin
  rule outside `ad-skins`.
- **R20** — `ui/presentation-exceptions.json` is the only audit escape hatch. Every entry
  names an exact file and rule, states the non-visual/data-driven or third-party reason, and is
  rejected when its target no longer exists or no longer violates the rule. A new exception is a
  conscious contract change, not an inline disable comment.
- **R21** — `ui/AGENTS.md` summarizes the presentation dependency direction, token
  decision tree, stable-hook rules, exception policy, prohibited skin state/provider work, required
  checks, and the need to read FS-12/TS-08. It is created before surface migration so every later
  coding agent receives the rules while editing beneath `ui/`.
- **R22** — A development-only visual matrix renders representative core components and
  feature surfaces from deterministic fixtures without calling provider CLIs or mutating user
  state. It is unreachable and absent from production routing/bundles, and supplies repeatable real-
  browser review input for FS-12.A1–A5.
- **R23** — A contract fixture applies deliberately high-variance test values and
  hook-scoped decoration in `ad-skins` to prove the seam without shipping a skin, selector,
  provider, preference, or production skin asset. The test asserts unchanged product copy, DOM
  order, actions, routes, state values, and feature-test behavior.
- **R24** — Migration proceeds in behavior-preserving slices: contract/checker and local
  agent guide first; foundation/tokens/assets/primitives second; then shell, Dashboard, agent screen,
  Archive, Settings, onboarding/overlays, and integrations. Each slice removes superseded selectors,
  passes the style contract plus affected tests/build, and does not combine a feature/state refactor
  with visual migration.
- **R25** — Completion requires zero stale legacy authority: no imported
  `global.css`, no unexplained raw visual values, no literal class without a selector, no unreferenced
  public hook/token, no third-party default palette, and no production skin state, attribute,
  stylesheet, or asset.
- **R29** — First-party UI does not call `window.prompt`/`confirm`; those input and
  confirmation flows use the core Radix Dialog convention that FS-12.R26 mandates.
  `ui/scripts/check-presentation-contract.mjs` (R19) gains a rule that fails on any browser-native
  prompt/confirm call under `ui/src`, including bare, `window`/`globalThis`, computed-property, and
  statically aliased references; it exempts only the development visual-matrix and test files, and
  the presentation-exception manifest (R20) is the sole escape hatch. The dialogs reuse existing
  feature-owned Radix behavior, form validation, and the
  backend-catalog, project-color, and client-derived group-label sources (R1); they add no API, SSE,
  persistence, or route change (R15), so no new server endpoint or migration is introduced.

### 2.2 Built-in skin selection

- **R30** — Built-in appearance selection uses no React theme provider,
  runtime CSS-in-JS engine, dynamic stylesheet loader, or browser-storage shadow preference. One
  application-level `AppearanceRoot` reads the existing React Query configuration projection and
  sets `data-skin="sky-grove"` on `document.documentElement`; Core removes the attribute. Core is
  the first paint while configuration is loading or failed, and a later config result or poll may
  change the marker without remounting routes. This is the narrow exception that supersedes
  R2's prohibition on production skin state while keeping Core structurally unskinned.
- **R31** — `styles/skins/sky-grove.css` is statically imported by
  `styles/index.css`, declares every rule inside `ad-skins`, and scopes every semantic-token or hook
  override to the documented `sky-grove` id. The CSS ships in the ordinary Vite bundle and makes no
  network request. Private `--ad-sky-grove-*` raw palette values may be declared once at `:root`
  inside that file so the inactive Settings preview can reuse them; they affect the application only
  when the documented root selector maps them to public semantic tokens.
  `presentation/contract.json` advances to version 2 and adds the finite built-in skin-id list;
  Core is represented by the absence of a skin marker, not by a parallel Core skin.
  This supersedes only R3/R9/R25's empty-production-layer statements; the cascade order, one CSS
  entry, complete Core fallback, approved-token/hook boundary, and stale-authority rules remain.
- **R32** — The config query cache is the sole browser projection of the
  durable preference. `AppearanceRoot` derives an effective id through a finite frontend allowlist
  that the contract checker verifies against the manifest and never makes its own request. The
  Settings mutation optimistically updates that same cache so
  selection is immediate, rolls the cache and root marker back on failure, surfaces the existing
  mutation error, and invalidates/refetches on success. Missing, empty, unknown, malformed, or
  failed configuration produces Core; Settings shows the server warning, unknown raw id, or query
  error instead of crashing the shell. No appearance value enters Zustand, component props, routes,
  project/session data, or launch composition.
- **R33 — retired 2026-08-01:** The initial Sky & Grove palette, diffuse depth, `6px`/`12px`/`20px`
  geometry, and card-leaf ornament are superseded by R38 after visual review found that combination
  washed out hierarchy and displaced a semantic agent-state cue.
- **R34** — The presentation checker accepts a production `data-skin` selector
  only inside `ad-skins`, rejects undocumented ids, rejects a skin rule outside the declared skin
  stylesheet/layer, and still rejects Core CSS that depends on a skin marker. It proves each manifest
  skin has production CSS, each skin public-token override is approved, Core retains exactly one
  definition of every public token, the Settings appearance variant has matching hooks/selectors,
  and the production bundle never imports the development fixture or a network URL. Private skin
  palette tokens are allowed only in the matching declared skin file and must be used by its active
  mapping or preview. The local UI agent guide is updated from its old absolute prohibition to this
  finite built-in-skin rule. This supersedes the
  production-skin bans in R19/R21/R23 only as explicitly described.
- **R35** — Syntax and diff renderers continue to consume live CSS custom
  properties and therefore follow the root marker without special state. The canvas-backed xterm
  adapter observes changes to the root `data-skin` attribute through one shared presentation helper,
  re-resolves computed colors, and assigns the existing terminal instance's theme without closing
  its WebSocket, recreating the terminal, changing dimensions, or losing content. The observer is
  disconnected during the existing terminal cleanup.
- **R36** — The development visual matrix can render paired Core and Sky &
  Grove fixtures from the same deterministic feature data, including the Appearance control and all
  FS-12.A10 surfaces. Its tests assert that selection changes only the root marker/presentation,
  behavior tests cover optimistic success/failure and polling changes, and real-browser review
  compares both appearances at the existing desktop floor. No stored pixel-baseline system is added.
- **R37** — The six preset project accents (FS-04.R39) are defined once as a single
  frontend source-of-truth constant — the canonical palette `Slate [100,116,139]` (default),
  `Blue [59,130,246]`, `Green [34,197,94]`, `Amber [245,158,11]`, `Rose [244,63,94]`,
  `Violet [139,92,246]`. No accent id becomes a CSS selector or a `contract.json`/skin entry: the
  swatches and the resulting card accent render through the existing inline project-accent data
  exception (R14), and the palette is not skin-overridable. The project card context menu is a
  cursor-positioned portal that reuses the agent menu's `context-menu` hook, portaling, and dismissal
  (FS-02.R38) and the Radix dialog convention (R29) for its Rename/Archive dialogs; the inline swatch
  picker adds no `window.prompt`/`confirm` call. Server-side color validation and the `/api/projects`
  shape are unchanged. Beyond the existing inset left-edge accent (retained), the accent is composited
  into each card's surface and border with `color-mix`, mirroring the existing
  `--ad-surface-subtle`/`--ad-surface-emphasis` derivations: a background wash of ~9% accent into
  `--ad-surface-panel` and a border of ~50% accent into `--ad-border-strong`, both derived from the
  single `--ad-project-accent` value so no new per-card inline literal is added (R14). The agent-state
  top bar is unaffected, and the mix proportions are bounded to preserve body-text contrast in Core
  and every skin (FS-02.R40).
- **R38** — Sky & Grove defines its raw palette once in its skin stylesheet and maps it to
  the existing public semantic tokens. Its reworked visual contract is:

  | Role | Value |
  |---|---|
  | Canvas / panel / raised | `#e8f4f8` / `#f4fafb` / `#ffffff` |
  | Primary / secondary / muted text | `#17332f` / `#34524e` / `#5c716e` |
  | Default / strong border | `#bed5d9` / `#3a675f` |
  | Primary action / secondary action / highlight | `#2f7058` / `#287a9b` / `#d5e9c6` |
  | Busy / idle / waiting / done / error / unknown | `#b46b1e` / `#687d7a` / `#287a9b` / `#2f7d5c` / `#b8454d` / `#829491` |
  | Technical background / surface / text / muted | `#102927` / `#183734` / `#eff8f6` / `#abc5c0` |

  The skin retains the bundled Core fonts and uses `4px`/`9px`/`14px` public
  small/medium/large radii, controlled one- and two-stage shadows, blue-white surface layering,
  evergreen structure, and low-contrast CSS-only contour/canopy linework on approved hooks. Skin
  decoration never replaces an agent state strip or another semantic-state cue. The skin introduces
  no glass, glow, decorative text, semantic-color alias, or asset that carries product meaning.
  Compact Core/Sky & Grove previews reuse the Core raw values and Sky & Grove raw values respectively
  rather than duplicating palette literals.
- **R39** — The transcript's presentation-only tool-run projection has one documented
  `tool-run` hook with `trigger` and `content` slots and collapsed/expanded states. It groups only
  normalized events already supplied by the feature owner, retains the original event nodes when
  expanded for their existing annotation behavior, and neither fetches, persists, folds, nor
  changes transcript data.

- **R40** — The transcript diagram renderer (FS-03.R37) joins the existing
  third-party integration seam of R13 rather than introducing a second styling path: one adapter
  module beside `syntaxTheme` and `xtermTheme` maps the core semantic `--ad-*` values into the
  library's theme, so the library keeps no independent default palette and diagrams follow Core and
  every skin. Because the library resolves its own colors while generating markup, the adapter reads
  computed values through the shared `resolvePresentationColors` helper rather than duplicating
  literals, and each mounted diagram reuses `observePresentationColors` to regenerate when the root
  appearance marker changes rather than introducing another theme signal. The library is a
  repository-owned bundled dependency loaded through a dynamic import, so
  it forms its own build chunk, never enters the initial bundle, and makes no content-delivery-network
  request (R10). Its version is pinned at or above the release that fixes the known diagram-source
  HTML-injection defect. A fixed host-owned 50,000-code-unit check runs before the library, and the
  pinned Mermaid external-image node grammar is rejected at that same preflight so it cannot perform
  its eager URL load; this is a deliberately unsupported Mermaid feature, not a second parser.
  Renderer initialization is host-owned and diagram directives cannot weaken those limits or enable
  interaction. Diagram markup reaches the DOM through one seam that disables the library's
  interactive features and sanitizes the generated markup with a directly declared DOMPurify
  dependency before insertion; that seam is the only place in `ui/src` permitted to insert
  renderer-produced markup, and it is recorded in the presentation exception manifest with its
  path, rule, and reason (R14, R17–R20). Markup the library generates at runtime is outside the
  static audit's reach, which is why the preflight and sanitizing seam, not the audit, are the
  controls. The seam preserves Mermaid's intrinsic root-SVG width cap, while the integration
  stylesheet gives the containing block and figure the surface's available width, centers the SVG
  and bounds its height, and lets the figure scroll any overflow; a compact diagram therefore stays
  centered at its intrinsic size rather than stretching, and wide or tall diagrams cannot escape
  the chat or reader surface. The react-markdown component map stays referentially stable for as long as a
  message stays mounted, including across the streamed deltas that extend its text, so neither a
  transcript scroll-state rerender nor a later delta remounts a settled diagram or repeats
  main-thread Mermaid work. The map therefore reads the current message text through a ref rather
  than closing over it. No elapsed-time timeout is claimed: main-thread Mermaid work is not interruptible, and
  adding an isolation runtime without evidence that the fixed input bound is insufficient would be
  disproportionate machinery.

### 2.3 Expanded chat panes on the card grid

- **R41** — **The dashboard chat pane composes the shipped chat surface;
  it does not become a second one.** The pane renders the existing `TranscriptView` and `Composer`
  components, which are already fully `agent_id`-parameterized and already own a per-instance scroll
  container and per-agent draft, autocomplete, and annotation state. Folding, follow-scroll,
  optimistic prompts, permission decisions, and diagram rendering are therefore the same code paths
  the agent screen uses, through the already-registered `foldTranscript` / `appendRenderedEvent`
  projection (INV §2). The pane adds no parallel transcript projection, draft store, or permission
  client, and `/agent/:id` keeps composing the same two components alongside the tabs, context
  meter, and runtime picker the pane omits (FS-03.R39).

- **R42** — **Pane geometry is grid-native and order-preserving.** An
  expanded card is a grid item spanning `min(2, perRow)` tracks of the existing
  `repeat(perRow, minmax(0, 1fr))` template (FS-02.R13/R47). `.card-grid` must set
  `align-items: start`: it currently declares only `display: grid`, so the default `stretch` would
  inflate every collapsed card sharing the pane's row to the pane's height. `grid-auto-flow` stays
  `row` and must never become `dense`, because dense packing reorders items visually and FS-02.R47
  requires that expanding never changes card order. A span that does not fit the row's remaining
  tracks wraps to the next row and leaves a gap; that gap is the accepted cost of preserving order.
  The pane has a fixed height, and its transcript is the only region that scrolls the conversation:
  streamed output moves the transcript, never the card, the grid, or the page, and the card's
  existing `overflow: hidden` continues to clip. The reused chat surface also brings two bounded,
  transient scrollers of its own — `.annotation-tray-body` and the `.composer-picker` popover
  (`ui/src/styles/features/agent.css`) — which are unaffected by this rule and keep their own
  behavior. An expanded card
  drops `.agent-card`'s `cursor: pointer` and hover-lift transform, which read as "this whole thing
  is a button" on what is now a reading and typing surface.

- **R43** — **Expansion joins the existing sortable and hook contracts
  rather than adding new ones.** An expanded agent id **stays** in the list handed to its block's
  `SortableContext`. This corrects the requirement as first written, which said the id was removed
  by the same filter that omits a collapsed section's cards: the shipped grid keeps it, because an
  expanded pane still mounts a sortable node and still occupies a wider-or-taller footprint than a
  collapsed card, so omitting it made every neighbour's measured-rect transform compute over a
  layout that is not on screen (FS-02.R47). Undraggability comes from `useSortable({ disabled })`
  and from withholding the drag grip, not from leaving the list. Each running/stopped block still
  gets its own `SortableContext` in render order, so dnd-kit's indices and measured-rect transforms
  keep matching the list the grid actually renders — the constraint FS-02.R45 already established. The expanded form is exposed through the curated
  contract as a `data-variant` on the existing `agent-card` component plus one named pane
  `data-slot`, added to `contract.json` in the same change; arbitrary pane descendants are not skin
  hooks (R14, §3.3/§3.4). Every className the pane ships has a defined selector in
  `ui/src/styles/features/dashboard.css` in the same change, because the build and Testing Library
  are both blind to CSS (INV §13). The pane's focus-cycling shortcut (FS-02.R50) is one keydown
  handler bound to the grid container rather than `window`, so it is scoped to focus inside the grid
  and cannot intercept keys for a dialog, context menu, or any other route.

  FS-02.R52's activation boundary is structural, not a set of exemptions. `AgentCard` today puts
  `onClick` and `onContextMenu` on its outer `<article>`, and the pane is composed inside that
  element, so every chat control the pane reuses would otherwise bubble a collapse and a card context
  menu out of an ordinary Send, permission decision, or autocomplete accept. The handlers therefore
  move to the card's header region for an expanded card rather than each pane control calling
  `stopPropagation` — an opt-out list is exactly the drift INV §2/§10 describe, because every control
  added to the pane later would have to remember to join it, and a missed one fails silently in a way
  no existing test would catch.

### 2.4 Active-project shell navigation

- **R44** — The active-project navigation required by FS-02.R54 and FS-12.R39 is one
  feature-owned `ActiveProjectNav` composed by `Header`. It consumes the existing `useProjects`
  React Query projection, the complete `useAgentStore` projection, and the current React Router
  match; it issues no request of its own and adds no Zustand field, layout/config value, browser
  storage, server shape, or persistence. A pure derivation sorts eligible configured projects by
  displayed title with project id as tie-breaker, adds the current configured non-archived project
  derived from `/project/:id` or the `/agent/:id` store row, and returns at most five visible entries
  plus the alphabetized remainder. If the current project is outside the first five, it replaces the
  fifth entry and both returned sets are re-sorted. Derivation runs from the current projections on
  every relevant change, so hydration pruning, route changes, stop events, and project archival
  cannot leave a retained navigation copy (INV §1/§2).

  `Header` keeps the primary links as primary navigation and appends this compact secondary group
  before the connection indicator. `shell.css` owns a four-region, non-wrapping header composition
  that fits the mark, five primary links, five compact project links, an overflow trigger, and the
  connection indicator at the 1024px desktop floor. Compact project links have a bounded width,
  ellipsized visible title, full accessible title, restrained `--ad-project-accent` tint/edge, and a
  structural selected marker independent of color. The accent is the existing project RGB custom
  property and receives one exact `ActiveProjectNav.tsx` inline-style exception under R14; no new
  token, public hook, skin selector, or presentation contract version is introduced. Core and Sky &
  Grove therefore use the same semantic construction.

  More than five entries render a locally controlled `+n` disclosure button and an absolutely
  positioned list of ordinary project route links. The disclosure closes on selection, Escape, and
  outside pointer press, preserves normal Tab/Enter link navigation, and has no new menu or motion
  dependency. A project-query initial load or failure with no cached catalog renders no secondary
  group and leaves every primary link and the connection indicator operational. The fixed cap is
  the complete overflow algorithm: no `ResizeObserver`, element measurement, recency state,
  breakpoint-specific item count, or second navigation row is added.

### 2.5 Grid stability, collapse controls, and card name legibility

- **R45** — **The pane occupies one track, and the grid template is
  what guarantees it.** FS-02.R55 is implemented by spanning a single column of the existing
  `repeat(perRow, minmax(0, 1fr))` template instead of `min(2, perRow)`, which makes an expanded
  card's grid area identical to a collapsed card's. Auto-placement then assigns every other card the
  same cell it held before the expansion, so no card can wrap to another row and the wrap-and-gap
  R42 accepted disappears with the two-track span; R42's remaining rules stand — `align-items: start`
  stays, `grid-auto-flow` stays `row` and never becomes `dense`, the pane keeps its fixed height and
  its internally scrolling transcript, and the card keeps `overflow: hidden`. The accepted cost
  moves: the pane's grid row is as tall as the pane, so collapsed cards sharing that row sit at its
  top with empty space below them. Packing them into that space requires either `dense` or a fixed
  `grid-auto-rows` with a multi-row span, and both reassign the cells of the cards after the pane,
  which is exactly the movement FS-02.R55 exists to remove; the empty space is therefore chosen
  deliberately over reintroducing it. No JavaScript measures, tracks, or compensates for layout
  here — the guarantee is the template, not a computed position (INV §1).

- **R46** — **Both collapse affordances are feature-owned composition
  over the existing expansion state.** The per-card control required by FS-02.R56 is a
  `components/ui` `Button` rendered inside the expanded card's header region, so it inherits the
  core and Sky & Grove button construction, focus ring, and hover feedback rather than defining its
  own; it calls the same `onToggle` the header region already calls and stops propagation so the
  header does not receive a second toggle. **Collapse all** (FS-02.R57) is a `Button` in the
  existing `PageHeader` actions beside `DensityControl`, rendered only when the grid's own rendered
  ids intersect the `expanded` list. It sets `expanded` to that list minus the ids the grid is
  currently showing, which is what preserves the out-of-project ids FS-02.R49 retains, and it flows
  through the one debounced `putLayout` effect that already saves order, density, groups, and
  expansion. Neither control adds a store field, a query, an endpoint, a confirmation dialog, or a
  second source of expansion state, and neither reaches the per-agent composer drafts, which stay
  owned by the chat surface (R41). Both are exposed through the curated contract: one named
  `agent-card` slot for the per-card control, added to `contract.json` in the same change; the
  toolbar control needs no new hook because `page-header` already exposes its actions region.

- **R47** — **The card name's wrap is a CSS-only change on the two
  existing name selectors.** FS-02.R58 is implemented in
  `ui/src/styles/features/dashboard.css` on `.agent-card-top strong` and `.agent-card-name-link` by
  replacing `white-space: nowrap` and `text-overflow: ellipsis` with a three-line clamp plus
  `overflow-wrap: anywhere`, and by lowering `font-size` from the shipped `1.45rem`. Sizes in this
  file are already literal `rem` values and no font-size scale token exists, so the smaller size is
  expressed the same way rather than inventing a scale; the `--ad-font-display` family, spacing,
  radii, and color continue to come from tokens, and no clamp, measurement, or size is applied from
  JavaScript or an inline style.
  `.agent-card-top`'s `auto minmax(0, 1fr) auto` template already gives the name a shrinkable track,
  so the grip and state badge keep their intrinsic widths while the name wraps inside its own track
  and cannot overlap them. Both skins inherit the change through the same selectors, and the
  deterministic visual matrix gains the long-name card FS-12.A16 checks.

- **R48** — **The expanded card's context figure reuses the shipped
  meter's derivation.** FS-02.R59 moves, and does not duplicate, the context reading: `ContextBar`
  keeps sole ownership of clamping `context_pct`, rounding it, choosing the low/medium/high ramp,
  and producing the visible `n% context used` label, and gains a compact form. Density and tone are
  orthogonal, so they take separate curated dimensions: the meter's `data-variant` stays the
  low/medium/high tone in both forms and the compact form is a `context-meter` state registered in
  `contract.json`. Folding density into the variant would leave the compact meter — the only context
  reading FS-02.R59 keeps on the dashboard — with no tone a skin could select on. `AgentCard` renders the
  existing `context` slot only while expanded, in the header region, and renders no context element
  while collapsed. A second rounding or threshold expression anywhere else is the drift INV §2
  describes, so the compact form differs from the full meter in presentation only.

### 2.6 Automatic pane opening on a waiting transition

- **R49** — **The transition is observed from `state_update` in the
  grid, not from the notification stream.** FS-02.R61 keys on the durable `state` field every
  `state_update` carries, which is self-correcting on a dropped frame (FS-02.R9), rather than on the
  `notification` event `internal/bus/bus.go` emits for the same transition. The notification is the
  wrong source twice over: `NotificationsEditor`'s per-type mute list filters it, so muting a toast
  would silently disable an unrelated layout behavior, and the server emits it once and never
  replays it, so a reconnecting tab would see nothing. No server, SSE, or endpoint change is part of
  this requirement.

  `CardGrid` owns the detection because it already owns the `expanded` list, the four-pane cap, and
  the set of ids the grid actually renders. It keeps one ref of the last observed `state` per agent
  id, written by the same effect that reads it, so the previous value exists in exactly one place
  (INV §2); nothing else in the client stores a shadow copy of agent state, and `agentStore` keeps
  its single-writer role.

  The record is a derived cache across a connection boundary, so it is reset there (INV §1). While
  `useAgentStore`'s `hydrating` flag is set and until `hydrated` is true, the effect only reseeds
  the record and expands nothing, and ids that `hydrateComplete` prunes are dropped from it. A
  reload, a reconnect, and a re-hydration therefore reseed rather than fire, which is what makes
  FS-02.R61's "newly observed" rule true instead of aspirational. Because the record lives in
  `CardGrid`, it is created and discarded with the mounted grid, which is the mechanism behind
  FS-02.R61's stated limit that a pane opens only while a grid is on screen.

  The initial layout read must also settle before transitions can open panes: until then the
  saved collapsed-group preferences are unknown. Observe and reseed during this read without
  replaying those transitions afterward. Both read success and the existing reported failure
  settle this gate, so a failed read does not permanently disable later automatic opening.

  An eligible transition expands through the same code path a person's click uses — the existing
  expansion branch that appends the id and applies R48's cap and recency — rather than a second
  expansion routine, so the cap, the least-recently-used eviction, and the persisted list cannot
  drift apart from the manual path (INV §2, §10). Eligibility reuses the grid's already-computed
  grouped/rendered set and the agent's `interface` field; it derives no second copy of which cards
  are on screen. Several eligible transitions arriving together are applied in observation order
  inside one state update, so React commits one layout change rather than one per agent.

  Observation order is a client index `agentStore` stamps on every update it applies, not the
  `updated_at` the payload carries. That field is a millisecond wall clock: a burst of transitions
  shares one value, and a stable sort over a tie falls back to whichever order the agent record
  enumerates, which is insertion order rather than transition order — so the wrong pane is evicted
  exactly in FS-02.A43's five-at-once case. The index lives beside `agents` in the store, which
  keeps it a single-writer value and drops it on every path that drops an agent (INV §1).

### 2.7 Run-page attention, pause actions, and declared outputs

- **R50** — **The run page renders the awaiting-approval state from the run's
  own data, and derives no second copy of it.** FS-14.R54's waiting state arrives on the run detail
  and `pipeline_update` shapes TS-03.R35 defines, and the run page reads it exactly as it already
  reads the attention reason — through the existing pipeline store, which stays the single state
  authority for the surface (TS-09.R23). The page does not inspect agent status, subscribe to the
  permission stream, or keep its own map of which agents are waiting; a run that is waiting says so
  because its own payload says so, so a reload and a reconnect render it identically to a live edge
  (INV §1). The waiting state uses the same attention presentation the page already gives a paused
  run rather than a second visual language for "needs you", and it is rendered from parsed,
  in-vocabulary data with an explicit fallback rather than an unlabeled blank (INV §8).

- **R51** — **Pause action copy is rendered where the action is, not in a
  branch that only sometimes shows.** FS-14.R55's explanations attach to the controls themselves —
  the reason beside the disabled **Continue**, the consequence beside each of **Continue** and
  **Retry stage** — so they render on every branch that offers the action, including the ordinary
  `blocked` pause. The current wiring places the one explanatory line inside the recovered-pause
  branch, where the choice does not exist; a person meeting the ordinary pause sees neither. The
  disabled control names its missing input through the same mechanism the start dialog already uses
  for this exact pattern (FS-14.R46) rather than a second one (INV §2), and the copy is an ordinary
  rendered element rather than a `title` attribute, so a test can see it and a pointer is not
  required to read it (INV §10, INV §13).

- **R52** — **A shipped payload field reaches a surface.** `report_outputs`
  already ships on the run detail shape and is drawn nowhere; FS-14.R56 renders it inside the
  timeline attempt that produced it, beside the summary, details, and checks that entry already
  draws, using the same bounded-text presentation those fields use rather than a new one. The
  named-values disclosure on a finished run is open by default, matching the frozen-setup disclosure
  beside it. No API, schema, or store change is needed — the data is present and parsed today, which
  is why this is INV §10's own case rather than a feature addition.

### 2.8 Docked annotation tray and annotation-block suppression

- **R53** — **The tray docks through the transcript region's own
  grid and a container query; nothing measures anything.** FS-13.R20 is implemented by making
  `.transcript-wrap` a container and a two-column grid whose second track exists only while drafts
  are pending, with `.annotation-tray` leaving `position: absolute` for that track. The threshold is
  a `@container` condition on `.transcript-wrap`, not a `@media` condition on the viewport, which is
  the whole reason one rule serves both surfaces: the dashboard chat pane (R41/R45) is narrow inside
  a wide window, so a viewport query would dock it and a container query does not. Below the
  threshold the existing absolute overlay rules apply unchanged, so the fallback is the shipped
  presentation rather than a second one. No `ResizeObserver`, element measurement, or
  JavaScript-applied width participates (INV §1), and the two forms are one component in two CSS
  states rather than two components, so the drafts, target selection, and send path cannot diverge
  between them (INV §2). While docked, `.transcript-view`'s `max(--ad-space-6, 10vw)` horizontal
  padding reduces, so the reflowed text column keeps its readable width instead of paying for the
  tray twice. FS-13.R22's roomier draft row is CSS on the existing `.annotation-draft` selectors,
  with the anchor promoted to its own heading element in `AnnotationTray.tsx`; every className
  shipped has a defined selector in `ui/src/styles/features/agent.css` or the desktop-only
  `annotation-drawer.css` in the same change, because
  the build and Testing Library are both blind to CSS (INV §13). The tray is exposed through the curated
  contract as one registered `annotation-tray` component added to `contract.json` in the same
  change, carrying its collapsed state and no variant: the docked-versus-overlay form is a container
  query nothing in the client can observe, so a skin hooks that form through the same query. The
  collapsed strip is `data-state="collapsed"`/`"expanded"`; individual descendants are not skin
  hooks (R8, R14). FS-13.R21's collapsed flag is a field on the existing per-source
  annotation draft record in `annotationStore`, so it rides that store's shipped persistence,
  30-day expiry, 20-source cap, and delete-with-agent path rather than adding a second browser
  storage key or lifecycle (FS-13.R16, INV §1).

- **R54** — **Suppressing the annotation prompt is one more
  rule in the shipped transcript projection, and it recognizes the block without respelling its
  format.** FS-13.R23 is implemented inside `appendRenderedEvent` in
  `ui/src/lib/conversation.ts` — the seam `foldTranscript` and the live append already share,
  the same place `permission_resolved` folding lives — so bulk replay, archive replay, and a live
  frame produce identical rendered lists by construction (INV §1/§2). Adding it to
  `foldTranscript` alone would leave the live path drawing an event the reload then removes. A
  `user_prompt` is dropped when the last already-rendered event is an `annotation` event whose
  `target.kind` is `self` and the prompt's text begins with the block's sentinel header. All three
  conditions are load-bearing: adjacency alone would swallow the message a person types right after
  assigning a batch to another agent, and the `self` check is what makes the non-self case
  structurally unreachable rather than merely unlikely. The sentinel is the only thing the client
  borrows from `runtime.FormatAnnotationBlock` (`internal/runtime/event.go`); the client does not
  reimplement the block's layout to compare against it, because a second spelling of that format
  would drift the moment either side changed (INV §2). It lives as one named exported constant whose
  comment cites the Go writer, and a Go test asserts the emitted block still starts with it, so the
  cross-language pair is pinned rather than assumed. The rule touches presentation only: `rawByAgent`,
  the transcript endpoint, the appended event, and the search index are untouched, and because the
  decision is made at render time it applies to transcripts recorded before it shipped.

- **R55 — The chat header holds two control groups with two different
  apply models, and they must not share state.** The runtime picker is staged: backend and model are
  local state compared against the agent's current runtime, that comparison reveals **Switch**, and
  only Switch sends anything. The live settings — fast mode (FS-03.R45) and effort (FS-03.R47) — are
  the opposite: they apply on change. Each live setting is held in its own state, excluded from the
  picker's changed-versus-current comparison, and excluded from the switch request body. While a
  backend or model is staged, the effort control is disabled and shows the staged model's default,
  derived from the catalog without touching the live value.

  This is a correctness constraint, not a layout preference. Folding a live setting into the picker's
  selection object would either send it through switch-runtime, which stops and restarts the CLI to
  change something the provider accepts live (FS-09.R56, FS-03.R47), or reveal **Switch** for a
  change Switch does not carry. The two groups must also read as different kinds of control, so a
  person who has learned "changes here need Switch" is neither misled into pressing it for a setting
  that already applied, nor left unsure whether an applied setting is still pending (INV §8).

  Its mutation follows the ordinary optimistic-free path this file already requires of consequential
  actions: the toggle shows in-flight, takes the server's returned applied value as truth rather than
  assuming its own, and on failure returns to the agent's actual fast mode with the typed reason
  rendered as product text — never leaving the control showing a state the server did not confirm
  (INV §8, INV §1). Because the applied value also arrives on the republished agent, the toggle
  derives from that agent field rather than holding a second copy that could drift from the card and
  the archive header (INV §2).

- **R56 — A held message is a transcript-tail affordance, not a
  transcript event.** The pending follow-up (FS-03.R48) renders at the end of the transcript beside
  the R29 waiting indicator, from client state keyed to the agent and rehydrated from the runtime's
  live hold snapshot on browser mount, and is never merged into the
  event list `foldTranscript` builds. Keeping it out of that list is what makes it structurally
  impossible for a live render and a reload to disagree about it (INV §1/§2, the rule this file
  already applies to the annotation-block fold): the server sends no event for a message it has not
  delivered, so the only truthful place for it is beside the list. The snapshot includes the last
  sequence present when the hold was accepted; only a matching user event with a later sequence
  clears it, so an older identical prompt cannot do so.

  It must read as not-yet-sent rather than as a sent message awaiting reply — the failure mode is a
  person believing the agent has already seen it — and it carries its own withdraw affordance
  (INV §8). Release on stop reuses the existing per-agent draft store rather than a second text
  store, and applies R36's newer-draft rule: write the released text only into an empty composer for
  that agent, never over text typed since (INV §2). Withdrawal (FS-03.R90) writes through the same
  draft store, which notifies every open composer for that agent of the new text.

### 2.9 File viewer beside the transcript

- **R57** — **The viewer docks through the transcript region's own grid,
  and the width cap relaxes by state rather than by measurement.** FS-03.R53 extends the mechanism
  R53 already established for the annotation tray instead of adding a second panel primitive
  (`INV §2`): `.transcript-wrap`'s grid gains a **leading** track that exists only while a file is
  open, and the `@container transcript` condition decides the docked form and the
  transcript-width form. No `ResizeObserver`, element measurement, or JavaScript-applied width
  participates (`INV §1`). The tray keeps the trailing track, so a docked tray and an open file
  coexist rather than compete. One thing a container query cannot express is FS-03.R53's relaxed
  content width, because `.chat-panel`'s `max-width` is set outside the transcript container: the
  panel therefore carries a `data-file-open` state attribute and CSS keys the relaxed cap off it.
  That is a state attribute of the same kind `annotation-tray`'s `data-state` already is, not a
  measurement, so R53's no-measuring rule stands. The viewer is one component in two CSS states
  rather than two components, so the open file, its line anchor, and its refusal state cannot
  diverge between the forms (`INV §2`).

  Content rendering reuses what ships. The file's text is drawn by `renderers/CodeBlock.tsx`, and
  its rendered Markdown form by the same `ReactMarkdown` configuration `AssistantText.tsx` uses —
  extracted into one shared Markdown component in the same change, so `rehypeSanitize`, the `code`
  override, and the diagram rules stay single-sourced and no second raw-markup insertion path is
  created (FS-03.R20/R37/R38, `INV §2`). The open file is not new client state: `?file=` and
  `?fileLine=` on the route are its single source of truth (FS-03.R54), so no store, context, or
  persisted browser key is added, and the pane's navigate-instead behavior (FS-03.R53) rides one
  more per-surface `TranscriptView` prop beside the shipped `annotationsEnabled` rather than a
  provider. The content read is an imperative call beside `getTrackedFiles`/`searchSessionFiles` in
  `ui/src/api/client.ts`, carrying the per-agent request token `FilesTab` already uses
  so a slow read cannot overwrite a newer one (`INV §1`). Every className shipped has a defined
  selector in `ui/src/styles/features/agent.css` in the same change, because the build and Testing
  Library are both blind to CSS (`INV §13`), and the viewer joins the curated contract as one
  registered `file-viewer` component in `contract.json` carrying no `data-variant` for the
  docked-versus-reflowed form, since nothing in the client observes which form is on screen (R53,
  R8, R14).
- **R80 (shipped 2026-09-30) — File annotations extend the transcript's existing selection machinery.**
  `TranscriptView` remains the composition owner for one annotation menu, one `annotationStore`
  tray, and the file viewer. A loaded `FileViewer` reports a valid selection into that shared seam;
  it does not mount its own tray, store, or delivery client. The selected excerpt goes through the
  existing `clipAnnotationExcerpt` helper, Copy goes through `copyText` and its visible-error path,
  and the shared menu adds the same draft action transcript selections use (INV §2/§8). With no
  non-whitespace selection wholly inside the loaded viewer, the handler does not prevent the native
  context menu and creates no draft.

  Source mode derives the containing 1-based range from `CodeBlock`'s shipped `data-file-line`
  nodes and emits one tagged file anchor with the exact selected text; rendered Markdown uses the
  same sanitized output and emits the tagged path-only form because rendered DOM text has no
  stable source-line mapping. Loading, error, and refusal states expose no annotation action.
  Reloading or replacing the viewer cannot mutate a captured draft, whose excerpt and displayed
  path are already point-in-time browser state. `AnnotationDraft`, the server payload, annotation
  cards, and tray labels gain the same additive discriminator in lockstep (TS-03.R49, INV §11),
  while tray caps/expiry/deletion, send behavior, and the three-column file/transcript/tray grid
  remain the shipped implementations. Focused tests drive actual selection ranges and the wire
  body rather than a helper-shaped fixture (INV §17).
- **R81** — **Context and runtime metadata extend the existing card composition.**
  `ContextBar` remains the only component that clamps and rounds `context_pct`, selects its tone,
  and composes its accessible label. It additionally accepts the optional TS-03.R50 raw pair and,
  only when both values are present, formats the exact unabridged integers with digit grouping as
  `used / total tokens` beside the existing percentage; compact and full forms consume that same
  output, and a missing pair leaves their shipped percentage-only label. No caller derives counts
  from the percentage or formats a second label (FS-02.R62, FS-03.R66, INV §2/§11).

  The expanded `AgentCard` reuses its existing backend/model/effort string and the registered
  `agent-card` `metadata` slot rather than creating a second runtime projection or control. The
  identity/name and quiet technical metadata occupy the header's content side; context, state, and
  Collapse remain a distinct action/status side that may wrap without overlap at the supported
  desktop floor. Empty effort produces no separator, long technical values wrap or clip within the
  card, and the fixed expanded height plus conversation scroll ownership from R75 remain unchanged.
  The existing `context-meter` label and `agent-card` metadata hooks are sufficient, so this adds no
  token, public hook, inline-style exception, skin branch, motion, or component framework. Focused
  component tests plus matched Core, Sky & Grove, and Studio matrix/browser views cover zero,
  unknown, long, and live-updating values (FS-02.R63/A44–A45; INV §8/§10/§13/§17).
- **R58 — Browser-local identifiers carry the Chuck name.** With FS-00.R19 the document title,
  the header wordmark component, the built-in skin name, and every on-screen product string say
  Chuck. The identifiers the browser itself keys on are `chuck-chat-drafts`,
  `chuck-annotation-tray`, `chuck.pipeline-builder-agent`, and the `chuck-events` SharedWorker.
  The one-time copy-forward from pre-rename keys was retired 2026-11-22 after the operator's
  cutover completed; no pre-rename key is read.

**R59 — Runtime-native activity stays subordinate to the conversation.** The experienced
operator's primary job remains reading the root exchange and intervening only when work needs
attention. `TranscriptView` and `appendRenderedEvent` own one `runtime-activity` projection used by
the full agent screen, dashboard chat pane and read-only archive (INV §2). Its reading order is root
conversation, nested child activity at the causal position, and a compact background-task summary
at the transcript tail while any task is active; completed child/task detail remains available by
disclosure without competing with assistant text.

The projection exposes one curated `runtime-activity` hook with `thinking`, `child`, `running-indicator` and
`task` slots plus active/completed/failed/stopped/disconnected states. Thinking is a subdued collapsed disclosure
and never reserves empty space after reload. Child sessions use restrained hierarchy and the
existing assistant/tool/diff/permission components rather than equal cards or a second transcript;
visual indentation is capped after two levels while labels retain ancestry. Background rows put
state before metadata, show **Stop** only for a live controllable task, keep the related tool call as
the output owner, and preserve the last state plus inline retryable error when Stop fails. A
disconnected child is read-only and states that its historical outcome is unknown rather than using
failure styling. Archived rows are read-only. The same composition works at the transcript container's narrow dashboard-pane
width and supported desktop floor in Core and Sky & Grove without a new tab, side panel, provider
label, raw color, token family or motion dependency. High-frequency updates use no entrance motion;
only existing state-color/typographic feedback changes, and reduced motion loses no information.
R146 replaces the tail task-list slot with a composer-side running indicator.

- **R60 (shipped 2026-09-23) — Run supervision uses the existing detail projection without a rail.**
  `RunBrowser` derives current/final stage position, the next human stage title, and each attempt's
  human title from the run detail's frozen template and stage-task fields. An absent or unmatched
  stage id reads *Untitled stage* (FS-02.R69) without inventing progress or a next stage. The existing
  result and runtime fields supply each attempt; no endpoint, schema, store, persistence, or second
  projection is added (FS-14.R79, INV §2/§10). The run page renders one timeline track and removes
  the setup/value rail and its sticky positioning. It reuses core tokens and the existing run,
  timeline, attempt, and action hooks; removing the obsolete `setup` and `values` slots updates and
  versions the curated presentation contract under R8. The bundled Sky & Grove skin has no rules
  targeting those slots. The start form and template editor retain their own disclosures and styles.
  R52's stage-local output presentation remains; its finished-run default-open value disclosure is
  superseded when this change ships. Focused interaction checks and Core/Sky & Grove browser views
  at the desktop floor and a wider viewport verify long output text, expanded attempts, attention
  actions, and unobscured stage content (INV §8/§13/§17).

### 2.8 Studio built-in skin

- **R61 (shipped 2026-09-23) — Studio extends the finite built-in appearance set.** Add the id `studio` to
  the Go write validator, frontend effective-id allowlist, Settings option list, and versioned
  `presentation/contract.json` skin list in lockstep; advance the contract version from 2 to 3.
  The existing `AppearanceRoot`, React Query config projection, optimistic save/rollback, Core
  first-paint fallback, and unknown-id warning remain the only activation path (R30–R32).
  `appearance_skin: "studio"` is the sole new stored/wire value; Core stays empty/absent, and
  `sky-grove` retains its meaning. There is no new provider, route, browser storage, migration,
  per-project preference, dynamic loader, or external skin source. Update `ui/AGENTS.md`'s
  currently singular production-skin description to match the finite three-appearance contract
  (FS-12.R42, TS-02.R36,
  TS-03.R45; INV §8/§10/§11).
- **R62 (shipped 2026-09-23) — Studio is one locally bundled skin stylesheet.**
  `styles/skins/studio.css` is statically imported by `styles/index.css`, keeps every rule inside
  `ad-skins`, defines its private raw palette only in the `--ad-studio-*` namespace, and maps only
  approved public semantic tokens under `:root[data-skin="studio"]`. The directional palette is
  canvas `#f4f8f7`, panel `#fcfefd`, raised `#fbfefd`, primary text `#263432`, muted text
  `#667571`, default border `#dce6e5`, forest support `#4e8068`, soft blue `#e2f0f6`, and
  restrained coral action `#e76d5b`; semantic state, destructive, permission, project-accent,
  and technical colors retain separate roles rather than deriving their meanings from the coral
  action. Existing bundled fonts supply Studio's friendly display/text and crisp mono roles;
  no runtime font or image request is introduced. Studio's open-canvas ornament replaces the Core
  `body::before` grid with a uniform radial dot repeat of approximately 1.2px dots on a 26px
  pitch in `#577d7a` at approximately 10% opacity. Opaque reading surfaces cover the ornament;
  the dot pattern never enters a transcript, form, dialog, technical block, or control. Studio's
  inactive Settings preview uses the same private palette and a miniature dot treatment, not a
  duplicated literal palette. All geometry, depth, and typography changes remain token or
  approved-hook overrides, not feature CSS values or new layout ownership (FS-12.R43/R45).
- **R63 (shipped 2026-09-23) — Product anatomy stays feature-owned.** Studio may override curated
  presentation hooks for existing cards, states, shell, transcript, controls, and overlays, but
  it does not replace their TSX, DOM order, content, route, event handlers, or sizing decisions
  that protect dashboard grid order and pane behavior. In particular, the expanded card continues
  to compose the shipped `TranscriptView` and `Composer` under R41–R49; no second transcript,
  mockup markup, transcript event projection, or chat state is added. If a visual treatment truly
  needs a public hook not already present, register and version that narrow product-native hook
  before using it, with the matching checker and fixture; implementation-class selectors are not
  a substitute (FS-12.R44; INV §2/§13).
- **R64 (shipped 2026-09-23) — Verification covers the third skin without weakening the first two.** The
  contract checker proves `studio` has one declared bundled stylesheet, active and preview
  selectors, only permitted tokens/hooks and private values, and no network import. The
  deterministic matrix uses the same feature data for Core, Sky & Grove, and Studio, including
  collapsed/expanded dashboard chat, status extremes, dense configuration, overlays, syntax,
  diffs, terminal, and the supported desktop floor. Component/config/API tests prove new-id
  persistence, immediate selection, rollback, unknown-id fallback, and Core/Sky & Grove
  non-regression; a real-browser pass checks the actual transcript pane, dot placement, contrast,
  focus, overflow, and technical renderer updates after switching. No pixel-baseline framework
  or behavior-only mockup assertion substitutes for rendered evidence (FS-12.A18–A20;
  INV §10/§13/§17).

### 2.9 Studio composition completion

- **R65 (shipped 2026-09-25) — Studio may own skin-scoped spatial composition.** The initial Studio sheet
  in R62 changes mostly semantic values and ornament; that is not the full R46–R49 result. Inside
  `ad-skins`, `:root[data-skin="studio"]` may now override layout, spacing, type scale, border
  weight, and surface grouping on documented public hooks and their documented slots for the shell,
  Dashboard, agent workspace, Tasks, Pipelines, Archive, Settings, onboarding, and overlays. This
  supersedes R62's prohibition on Studio layout ownership and R63's prohibition on Studio sizing
  changes only; it does not give presentation authority over feature data or behavior. Keep Core
  styles and Sky & Grove selectors intact, and do not make either depend on Studio values. The
  Studio sheet remains the sole skin-specific source rather than a second component library or
  provider (FS-12.R46–R49, INV §10/§13).
- **R66 (shipped 2026-09-25) — Structural support is neutral and minimal.** Prefer the existing
  `data-ui`/`data-slot` surface and CSS layout over rewriting components. Where the requested
  composition cannot be expressed without selecting an implementation class or an undocumented
  descendant, add the smallest product-native wrapper or slot in the owning feature, register it
  in `contract.json` with a version advance, and keep the same semantic DOM reading order,
  handlers, accessible labels, state derivation, and children in every appearance. Components do
  not branch on `studio`, copy the Make prototype's markup, or build a second transcript or
  appearance-specific route. Shared markup changes must render with unchanged Core and Sky & Grove
  geometry and behavior (R7–R9/R26–R28, FS-12.R44/R48, INV §2/§13). The composition repair advances
  the contract to version 4 for neutral shell `header`/`brand`, `composer`, pipeline-section/workspace,
  and appearance-preview slots; the presentation checker rejects implementation-class selectors in every
  production skin.
- **R67 (shipped 2026-09-25) — Existing layout contracts bound Studio's freedom.** The dashboard keeps the
  persisted `perRow`/gap template, one-track expanded pane, fixed pane height, row order, and
  internally scrolling real transcript under R41/R45 and FS-02.R55; visual card hierarchy must
  fit those dimensions rather than silently changing density or shifting neighbors. The compact
  header still fits primary and active-project navigation plus connection state at 1024px under
  R44 and FS-12.R39. The agent workspace preserves file-viewer docking, annotation behavior,
  conditional Terminal, and composer focus; task, pipeline, archive, Settings, and onboarding
  surfaces preserve their existing action/validation order. No CSS visual reordering may make
  keyboard or screen-reader order disagree with the reading path (FS-12.R47–R49, INV §8/§10).
- **R68 (shipped 2026-09-29) — Composition is a separate acceptance gate from skin activation.** Extend the
  deterministic matrix only with representative content/states the shipped fixture lacks; do not
  duplicate feature components or construct a Make-derived dashboard. Real-browser review compares
  Core, Sky & Grove, and Studio at 1024px and a wider desktop viewport for the exact route/state
  set in FS-12.A21–A23. Record evidence of changes in spatial hierarchy and text measure on each
  named surface, including a desaturated side-by-side comparison; a palette-only diff fails even
  when R64's token/contract checks pass. Focused behavior tests protect interaction parity,
  while presentation-contract/style checks protect every new slot or skin selector. No stored
  screenshot baseline is introduced (INV §10/§13/§17).

### 2.10 Compact agent and automation setup

- **R69 (shipped 2026-09-26) — Disclosures are feature-owned composition over existing state.** Implement
  FS-01.R37/FS-12.R50 within the existing New Agent form and its runtime-selection helpers; reuse
  existing HTML/Radix and tokenized form treatments. Keep draft values owned above conditional
  content so collapsing cannot reset or reinitialize them. Visible summaries derive from the same
  ids/values that build the submitted request, not a second default resolver; duplicate display
  names never become identity. Preserve configured-default resolution and terminal/effort/fast gates.
  Validation reveals the owning disclosure before focusing a control; global errors and source or
  compatibility warnings remain outside it. Add no saved disclosure preference or UI mode, generic
  form framework, dependency, API, or persistence shape. Extend public presentation hooks only when
  the changed structure needs them, updating their contract and skin consumers together.
- **R70 (shipped 2026-09-26) — Native linking retains one connection implementation.** Give the existing
  ConfigSourcePanel a compact onboarding presentation or extract only its shared connection seam;
  do not duplicate preview/bind/import orchestration. Settings keeps its existing full inspection
  surface, while onboarding owns a Details disclosure. Both remove the unavailable detached-copy
  controls and preserve ordinary unlink. Derive the wizard's applicable steps from the selected
  backend's actual type, including resumed entry, instead of fixed indexes plus a Claude fallback.
  Preserve mutation claims, consent ownership, source/backend query invalidation, catalog drafts,
  and the mounted-wizard latch; no additional onboarding server flags or source-write authority are
  introduced. FS-04.R49 and FS-08.R35–R36 own the observable contract.
- **R71 (shipped 2026-09-26) — Dependency pickers project existing task/run queries.** Share the dependency
  selection/serialization used by Create and Re-arm within the Tasks feature (INV §2). Use
  `useTasks(project)` and the existing paginated `usePipelineRuns()` projection, filtering loaded
  runs to the selected project and exposing explicit next-page loading without fetching the entire
  history automatically. Distinguish no matching rows yet from exhausted history; errors retain
  draft selections. Named and manual input use one typed source kind/id and outcome set, serialized
  into the existing TaskArmInput. Source-specific outcome choices follow FS-16.R3/R13; source and
  project changes cannot silently turn a hidden invalid outcome into a valid different request.
  Re-arm keeps its full-set replacement request and server graph validation. Context attachments
  stay explicit ids under Advanced: there is no browser context-discovery endpoint, so this effort
  adds none and does not repurpose agent-scoped MCP discovery. No task schema or authorization change.
- **R72 (shipped 2026-09-26) — Pipeline runtime disclosure preserves resolved request semantics.** Refactor
  RunStartForm's existing assignment fields into the shared compact summary/disclosure for inline
  and dialog usage; the dialog becomes Setup → Review under FS-14.R80. Keep the existing configured
  runtime default resolution, explicit orchestrator/dedicated_assignments payloads, capability
  validation, request id and conflict-confirmation handling. Proposal hydration supplies exact
  values independently of defaults: toggling a disclosure is not an edit, while changing a value
  invalidates the existing exact-proposal confirmation. Review includes fast as well as backend,
  model and effort. Named diagnostics open the owning pane/disclosure before focusing it. Runtime
  choices stay frontend drafts until the existing start operation freezes them; no template,
  pipeline state machine, run-detail, retention, or transport change is introduced. Focused component
  tests cover request equivalence and recovery; FS-12.A24 owns the rendered gate for R69–R72.
- **R73 — The phone app is a separate, phone-first entry.** `ui/remote.html` with
  `ui/src/remote/` is a second Vite entry in the same build and embed (TS-13.R14). It has its own
  compact shell designed for phone widths (360–430px), not the desktop shell or the 1024px
  desktop floor. R111 supersedes its original Core-only palette restriction. It reuses `ui/src/api` and the existing
  transcript, diff, and permission rendering primitives where they fit a phone, rather than forking
  them. It ships a web-app manifest (`display: standalone`) and a service worker limited to push
  display, notification click routing, and caching the app shell; it never caches API responses.
  The desktop bundle does not import `ui/src/remote/`.

### 2.11 Shared creative-workspace layout and finish

- **R74 — Shared composition has one owner, independent of appearance.** Promote the
  approved Studio composition into the appropriate `ad-features` styles and repeated construction
  into `ad-components`; shared semantic values remain in `tokens.css`. Core renders the complete
  upgraded layout with no skin marker. Remove superseded layout/type-scale/radius overrides from
  both production skin sheets so the three current appearances share geometry, measures and
  hierarchy; retain their private palettes, semantic color mappings and canvas ornament. Depth uses
  shared shadow geometry with palette-derived color, not per-skin offset/blur differences. Do not
  copy Studio selectors into a second stylesheet, introduce a theme provider/layout mode or branch
  components on appearance. This supersedes R65's instruction to keep the other layouts intact and
  R66's unchanged-Core/Sky-geometry clause, not R9's extensible future-skin seam (FS-12.R52/R56–R57;
  INV §2/§10/§13).
- **R75 — Card and composer geometry is content-driven inside existing bounds.** The
  expanded card explicitly allocates a content-sized header and `minmax(0, 1fr)` conversation
  region within its existing fixed height; spare height never stretches implicit header rows.
  Preserve R41/R45's one-track grid, persisted columns/gap, scroll ownership and neighbors.
  Apply the same compact action construction to the real shared `Composer` in dashboard and
  full-agent contexts: actions align within their own content-sized region rather than inheriting
  textarea stretch. Card identity/metadata/preview spacing, quiet drag grip and soft resting depth
  are owned by the existing card/primitive styles. Remove empty decorative indicator space without
  removing real mail/sent content or handlers. All reusable values use existing semantic tokens,
  extending the public token contract only for a genuinely missing role (FS-12.R53; INV §2/§13).
- **R76 — Agent and Tasks polish uses existing feature composition, not replacements.**
  `agent.css` owns the compact identity/runtime/context header, tabs, prose measure and aligned
  composer. Technical blocks, file-viewer expansion and container-query annotation docking retain
  R53/R57's layout/scroll behavior. Unsupported live-settings content leaves no decorative frame;
  capability ownership and staged/live apply semantics remain in the existing feature. `tasks.css`
  owns inset authoring padding, bounded form measures, field grouping, content-sized actions and
  ledger row rhythm; narrowly necessary wrappers remain in `TasksPage` with unchanged semantic
  reading order, draft ownership and submitted payload. Preserve R69–R72's compact setup contracts
  rather than restoring prototype fields or inventing task semantics. Base feature selectors may
  address their owned classes; skin selectors continue to use only public hooks. Register/version
  a new hook only if an actual skin consumer needs it (FS-12.R54–R55; INV §8/§13).
- **R77 — Project tabs keep one navigation projection and construction.** Refine existing
  `ActiveProjectNav`/`shell.css`, using the shared text font, restrained tab geometry and accessible
  selected/hover/focus treatments. Retain R44's catalog/store projection, alphabetical order,
  five-link/current-project rule, overflow disclosure and single-row desktop fit. Project RGB stays
  the existing exact inline-data exception; no independent query, browser measurement algorithm,
  route, state, storage or overflow implementation is added (FS-12.R58; INV §2/§8/§13).
- **R78 — Badge motion is state-driven CSS, not lifecycle bookkeeping.** Use the existing
  `StateBadge`/`Badge` construction, semantic state colors and indicator. Busy receives approximately
  2.4s smooth cycles; error and `waiting_input` approximately 1.2s. Animate indicator/emphasis
  opacity without hiding text, changing layout or moving the card. Scope this recurring effect to
  live running agent cards, excluding stopped/archived/read-only cards even if their last state was
  busy/error/waiting. Keep the existing badge status/label contract; the owning card's existing
  effective `data-state="stopped"` suppresses pulse rather than inventing a stopped badge status.
  Existing feature-owned `running`/archive values determine eligibility; do not
  add a status enum, permission subscription, synthetic pipeline-to-agent mapping, timer, persisted
  animation flag or transition observer. State changes cancel the prior CSS animation naturally.
  `prefers-reduced-motion: reduce` removes the pulse but keeps the strong static state treatment.
  This is explicitly sustained state indication under FS-12.R59, not the workflow's transition-only
  lifecycle celebration; reload in a live state may pulse. Add no motion dependency. Existing busy
  indicator animation is replaced, not stacked with a second pulse (INV §8/§13).
- **R79 — Completion proves shared geometry and finish, not just recoloring.** Extend the
  existing deterministic matrix only for missing FS-12.A26–A31 cases. Matched content and confirmed
  1024px/wider viewports must show the common layout and palette-specific appearance; compare
  desaturated geometry plus normal-color depth/status legibility. Record revision, actual viewport,
  route/state and rendered evidence; timed observation and reduced-motion checks are required for
  pulse cadence. Focused regressions protect navigation/card/composer/task behavior and missing/live
  capability cases; style-contract checks protect selectors/tokens/hooks, followed by the applicable
  TS-06 closure matrix and generated embed, never a hand edit to `dist`. No pixel-baseline framework
  or duplicate feature fixtures are added. This supersedes R68/A21's Studio-only compositional
  distinction when the shared upgrade ships; other existing acceptance debt remains independently
  open until its evidence exists (INV §10/§13/§17).

### 2.12 Tasks relationship view

- **R82** (shipped 2026-10-03) — **Project sections reuse the task query family.** Implement FS-16.R41–R45
  in the existing Tasks feature. Enumerate the existing project catalog, including archived project
  definitions with retained work, and reuse `GET /api/tasks?project=` and `TASK_QUERY_KEYS.project`;
  absence of the route's project parameter means All projects, not the first project. Share query
  options between single-project and multi-project consumers rather than duplicating the request,
  schema or cache. Admit at most four concurrent project task reads for this page, cancel queued
  reads on scope change/unmount, and retain no second global task store or event history. Existing
  React Query cache lifetime remains authoritative. Each section owns loading/error/stale feedback;
  incomplete aggregate counts are labelled as such. Mutations invalidate their actual task project;
  task events and reconnect reuse the existing task-family invalidation. A focused unknown project
  is reported rather than replaced silently. No all-project endpoint, protocol change, persistence
  migration, background polling, or history-retention change is introduced. Existing HTTP full-list
  behavior is reused, not extended into recursive per-task or per-ancestor fetches.
- **R83** (shipped 2026-10-03) — **The frontend preserves the existing task wire meaning.** Extend the shared
  task schema with `waiting`, lineage (parent/run/stage/creation-attempt ids), result details/outputs,
  timestamps, continuation/resume flags, pending yield/release and cleanup fields needed by this
  view. Match the existing Go JSON shape, including omitted/null collections and optional fields
  (TS-10.R25–R35; INV §11). A ready task with `continuation_pending` is ready-to-resume, not a new
  durable state. Pending cleanup overrides a simplistic finished/waiting visual summary without
  altering the immutable outcome. A waiting task's watch set is not present in the task-list
  projection: say waiting for work updates, without claiming its arms or every child are the watched
  set. The shared feature state/action projection consumes server `retry_eligible` and preserves
  stage ownership restrictions; mere run lineage does not mean a task is the authoritative stage.
  When detail opens for work with run lineage, reuse the existing run-detail query and match its
  `stage_tasks[].task_id` before exposing stage-restricted Cancel, Retry, Record result, Re-arm or Delete controls;
  during unavailable ownership data show the run link and the reason those controls are withheld.
  Do not load every run merely to render project rows. Keep unavailable metadata explicit and server
  refusals visible rather than broadening eligibility.
  Creator/assignee labels resolve through existing agent identity data when available, with stable
  id fallback; never request every archived transcript to obtain a display name.
- **R84** (shipped 2026-10-03) — **One feature-owned projection derives related-work groups.** Index each
  project's task snapshot by stable id. Build typed prerequisite links from task work-result arms
  (source → dependent), and delegation links from parent lineage (parent → child). Use undirected
  connectivity of known same-project task nodes only for grouping; keep typed/directed relations
  for display. Creator, pipeline id, and signal name are metadata, not extra graph edges. Dangling
  references render as labelled unavailable relationships and never bridge projects or fabricate
  task rows. Build indexes/components once per changed snapshot in O(tasks + links), using visited
  sets rather than recursive path enumeration. Delegation and dependency together need not form
  a DAG, so no combined-graph topological assumption is allowed. Order rows by prerequisite topology
  with created-at/id tie breaks; delegation is a separate labelled relationship, not a false
  chronology. Guard incomplete/invalid inputs with deterministic ordering and explicit missing data.
  Each task has one row keyed by project/id, and branching/joining links reference that row.

  Project headings use readable name/id order. Within a project, attention groups precede other
  unfinished groups, with created-at/id tie breaks; settled history orders by latest available
  finish timestamp. Groups use deterministic member identity and retain expanded task/draft state
  by task id when membership changes. A selected task's group stays mounted while inspection or an
  action is in progress, even when it becomes settled. Classification into history requires all
  members finished and no pending release/yield or unresolved cleanup. No grouping result is stored
  in the database or used to decide execution, cancellation scope or authority.
- **R85** (shipped 2026-10-03) — **Connected rows belong to the shared presentation system.** Use semantic
  lists, existing buttons/badges/disclosures, feature-owned `tasks.css`, and the existing tokens and
  hooks across Core, Sky & Grove and Studio. Task title/state and wait explanation lead; shallow
  connectors plus textual relationship references preserve branches and joins without infinite
  indentation or a pan/zoom canvas. Task detail expands inline. Long settled stretches may use
  counted disclosures, but all members remain reachable and boundary relationships stay legible.
  Creation follows all project sections/history in DOM and keyboard order; existing form state,
  validation, prerequisite picker and signal request semantics are reused with concrete project
  ownership. This narrowly supersedes R76's unchanged Tasks reading-order clause, retaining its
  styling seams and R69/R71 draft/picker rules. Do not add a graph/motion dependency, new skin,
  synthetic progress percentage, ETA, or animated connector. State updates are immediate; do not
  animate row reordering. Loading, empty, partial, stale, attention and settled states are explicit.
  Projection fixtures cover branches/joins, mixed edge types, missing records, cleanup and duplicate
  names; wire fixtures include Go-produced waiting/lineage shapes. Rendered acceptance follows
  FS-16.A27–A29 before the planned tags are removed (INV §2/§7/§8/§10/§11/§13/§16/§17).
- **R86** — **Notices and steer-backgrounded tools reuse the transcript fold.** Register
  TS-04.R80's `notice` event in the shared `foldTranscript` / `appendRenderedEvent` seam so live,
  reload, archive and phone render one identical compact row: an existing badge carrying the
  severity label (`info` neutral, `warning` the existing warning tone), the title, and the optional
  description as secondary text, with no bubble, avatar or motion, styled with existing tokens in
  every skin (`NoticeRow`). A tool call TS-04.R81 links to a background task keeps its row and
  adds a textual "Continues in background" state (or "Ran in background" once the task settles),
  derived by the one `markBackgrounded` projection that the desktop transcript, Think Tank activity
  and phone conversation share; the desktop task row names the same tool. No new component
  family or dependency. Live notices never enter the card preview. Component tests cover each severity, unknown→`info`, replay order and the
  backgrounded state (FS-03.A48–A49).

- **R87** — The Think Tank page composes existing conversation/content, participant-card,
  file/command, permission and annotation seams under TS-14.R15–R16. Source unions distinguish
  room anchors from agent transcript anchors; renderer/tool grouping is actor/attempt-scoped.
  Add the route and stable room hooks to the presentation contract and all appearances together.
  The reading order is goal/phase → attributed discussion → current action, with compact participant
  identities and ordinary card links. Queued input, pending pause/end, private-work wait, failure,
  closing, judge and retained-source states have explicit text and applicable controls. Preserve
  drafts and origin labels; no new styling framework, decorative motion or phone room surface.
  Rendered validation is owed at implementation, not inferred from existing screenshots.

- **R88** — One shared `AutoGrowTextarea` in `ui/src/components/ui` owns FS-02.R66: it
  sets height from `scrollHeight` on value change and resize, accepts an optional max height
  (composers pass `40vh`, overflow scroll beyond it), and every `<textarea>` in `ui/src` uses it
  (INV §2). The global `textarea` rule changes `resize: vertical` to `resize: none`. CSS
  `field-sizing: content` is not relied on because Safari support is not guaranteed for the shipped
  WebKit targets.

- **R89** — FS-02.R67 icons are inline SVG components in `ui/src/components/ui/icons.tsx`
  using `currentColor`; no icon dependency is added. Icon buttons carry `aria-label` and `title`,
  keep existing classes/data-slots, and every new className has a selector (INV §13).

- **R90** — FS-02.R68 leaves only the state badge and Collapse in `.agent-card-header-actions`,
  the expanded header row's trailing grid column; the context meter renders as the sibling row
  `.agent-card-context` below `.agent-card-top`. Collapsed cards are unchanged.

- **R91** — FS-02.R69 labels come from one shared helper, lifted from
  `NewAgentModal`'s `displayLabel`, that returns the readable name and appends `(id)` only for
  duplicate names within the list (INV §2). All `name (id)` renders identified in selectors and
  status labels switch to it (`ui/src/lib/labels.ts`); the fixed, unique `BACKEND_TYPE_LABELS` just
  drop their type suffix. Option `value`s and keys stay ids. The same module's `agentName` and
  `projectTitle` supply FS-02.R69's neutral missing-name phrases, so no surface re-derives an
  id fallback. FS-02.R70 filters `archived`
  projects from the Tasks page's all-projects list and filter only, leaving an explicit focus as is.

- **R92 (shipped 2026-10-08)** — FS-16.R46–R47 extend the existing `taskWork.ts` projection/Tasks rows with
  parent-lineage child indexing and a pure visible-row projection; never derive descendants from
  `WorkRow.depth` or prerequisite topology. Preserve R84's dependency ordering/group membership.
  Build descendant counts/state summaries with bounded iterative traversal and visited guards,
  without enumerating graph paths or fetching hidden tasks. Missing/cyclic lineage renders visible
  with an unavailable relationship rather than losing rows. Retain one row per project/task;
  boundary prerequisite links reveal the recorded ancestor path. Inspection/mutation pins and their
  ancestor paths override hiding until released. Descendant toggles are separate sibling Buttons
  with accessible expanded state, counts, keyboard focus and controls identity, never nested inside
  the existing detail button. After permitted hiding, focus moves to the controlling visible parent.
- **R93 (shipped 2026-10-08)** — Collapse choices belong to a feature-owned sessionStorage map keyed by
  project/task identity, shared across Tasks route mounts in that tab. Store only collapsed ids;
  absent ids expand. Bound to 5,000 choices, evict least-recently changed on overflow, prune only
  from authoritative complete project reads/deletion, and tolerate storage errors by retaining
  in-memory session behavior. Refetch/group changes do not reset nested choices or detail drafts;
  filter changes do not interpret unloaded tasks as deleted. Session end removes choices naturally.
  Reuse existing task CSS, semantic tokens, badges and disclosures in all appearances, with instant
  state changes and capped visual indentation. No motion/library, server setting or graph canvas.
- **R94 (shipped 2026-10-08)** — FS-14.R85 repairs `.pipeline-warning` through the existing paired semantic
  technical background/text tokens, with explicit text treatment for children and normal shared
  button states. `RunStartForm` currently inherits text on a technical background (`pipelines.css`);
  verify this source hypothesis in the actual modal/inline surfaces in all appearances. Do not change
  acknowledgement handlers, warning content or form state. Browser contrast/focus/pending-state
  acceptance is FS-14.A51; DOM tests alone cannot close it.
- **R95 (shipped 2026-10-08)** — Think Tank template controls extend the stage editor and Setup → Review
  runtime summary/customization; preserve draft state, exact-proposal values and invalid-field focus.
  Run/Tasks rows name Think Tank execution and link to the existing full room route; room headers
  link back to the run. Current room phase, judge output source and valid room recovery lead rather
  than a synthetic standing-agent link. Use the current room UI/renderers and shared hooks; extend
  the presentation contract for any new public slots in all three skins. Rendered closure exercises
  FS-14.A50–A51 and FS-16.A30, with no phone room workspace added.

- **R96** — FS-02.R71/FS-21.R43–R44 extend the existing `RoomList` feature projection
  into distinct room navigation cards after the project agent grid, one row per room independent
  of `CardGrid` density/order. Archive uses titled room discovery without acquiring agent-grid
  layout. Every `RoomList` reads and writes one `localStorage` collapse key; the failed-read
  message sits outside the collapsible body. Use existing Surface/Badge/Button/link seams, semantic depth/radius/spacing and full
  wrapping member identities. Read title/state → quiet goal preview → roster/allowances → current
  room activity/attention; judge state is separate. Preserve independent link focus, loading/error
  and retained tombstone states. This refines R87's goal-first hierarchy to compact title/state;
  the full goal remains available without competing with conversation. No provider-agent card,
  duplicate layout setting, dashboard grouping system or new motion is introduced.
- **R97** — FS-21.R46's room composer uses the ordinary `composer` construction,
  shared `composer-input`/actions/picker styling and public `data-ui="composer"` hooks; it receives
  the same R88 `AutoGrowTextarea` and R89 Send icon as ordinary chat. Extract only repeated visual
  markup if needed; feature-owned room send/queue state remains separate from private Send/Steer.
  Do not use the agent-bound `Composer` request handler to submit room input. The conversation
  region owns scrolling and anchors the same bounded reading-measure input beneath it; the roster
  and Files/Commands never turn the input into a side form. Use normal Enter/Shift+Enter and picker
  precedence, with a visually hidden accessible input label and truthful adjacent pending/error
  feedback. Extend the existing autocomplete hook/picker with discriminated participant versus file
  items, stable id/range selection and grouping labels; preserve file context selection and `#`
  behavior. Do not create another suggestion engine or a room-specific textarea style.
- **R98** — FS-03.R71–R72 extend `ChatPanel`/`TranscriptView` with a compact room cue,
  Think Tank tab and source-attributed host synthesis row. Use room-title membership queries under
  TS-14.R27, including idle/ended memberships; do not scan only busy-agent turns. Fixed membership
  and source identities own links, not labels; deleted room/agent links become truthful unavailable
  text. Header accent is restrained and independent of lifecycle status colors. Full room goal and
  explanatory Send/Steer text live in the tab, keeping ordinary header height and transcript first
  view. Merge the TS-14.R26 result query by immutable result identity and captured completion anchor
  in a pure renderer projection shared by live and archived desktop chat; do not emit fake provider
  events or duplicate the result row on replay/refetch. Tool arguments do not replace that row. Use the
  existing Markdown/content seam and a clear synthesis/source label; retained result body remains
  visible when the room is deleted. Query completion/failure and room switches preserve current
  drafts and reject stale replies. Existing annotation source availability remains explicit.
- **R99** — FS-21.R47 speaker tints are a finite shared semantic palette keyed by fixed
  room member order, with one distinct slot for each of the at most 32 participants and a separate
  judge slot. Retained identity/order keep the same mapping through reload/deletion; judge retries
  use the judge-role slot. Define colors only through Core tokens and supported skin overrides,
  deriving feature treatments from those roles. Update the presentation contract for the bounded
  speaker-slot hook/token family and any new room-card/tab/result hooks; no raw feature colors or
  unlisted inline visual values. Tints appear behind contribution prose and on a quiet roster cue,
  not as permission/state meaning or a recoloring of syntax/diffs. Names and textual states remain
  primary identity/status signals. No decorative animation, new appearance or style dependency.
  Closure renders FS-21.A33–A34/A37 at 1024px/wide in all three appearances, with matched ordinary
  and room composer inputs, long goals/names, dense/concurrent openings, live ceiling edits,
  failure/pending/ended states, keyboard focus and retained judge results. DOM tests do not close
  visual parity or contrast.

- **R100 — Turn activity extends the shared transcript presentation.** FS-03.R73–R77
  extend the existing normalized `foldTranscript`/`appendRenderedEvent`, `nestActivities`,
  `groupTranscriptRows`/`ToolRun` and event-renderer seams; add one shared pure turn projection
  over supplied normalized events rather than a second transcript reducer. Partition root turns
  at root `turn_end`, never child `turn_end`, permission waits, `busy=false` alone or an in-turn
  `user_text` (Steer). Preserve sequence/activity identity and original event nodes. Session/backend
  boundaries fence incomplete history without claiming success; an unclosed tail remains partial
  with its original content and actionable approvals. Render one **Show activity** trigger for a
  proven completed root turn with hideable content, at its first activity position. The trigger
  controls all hideable segments of that turn in place; leave visible user/Steer/response/status
  nodes at their causal positions rather than moving or duplicating them into a summary.
  This supersedes R39's uninterrupted-only scope at the completed-turn level and R59's default
  collapsed thinking clause; both existing shared ownership and presentation-only constraints stand.
- **R101 — Visible response selection is structural and conservative.** For each
  completed root turn, select its last normalized root `assistant_text` passage as the visible
  response and hide earlier root assistant passages in activity. Consume the shared fold's merged
  passage unchanged: ephemeral thought insertion, task updates and renderer rerenders cannot
  split or concatenate durable assistant text differently. No regex, prose classifier, provider
  name/version inference, new channel, synthetic final event or API payload rewrite is introduced.
  Child assistant text stays in its attributed child scope. Calls/results/related diffs and
  completed child detail remain causally inspectable through the existing renderers inside activity.
  Root errors, terminal reasons and unresolved root/child approval controls remain outside hidden
  segments. Active background work continues through `collectTasks`/`BackgroundTaskList` with
  existing runtime authority and tool-output ownership; neither root collapse nor child disconnect
  fabricates its terminal state. Room attempt rendering scopes keys and boundaries by attempt;
  FS-21's canonical contributions/synthesis are not assistant-text activity to hide.
- **R102 — Collapse state is local, bounded and transition-owned.** Each mounted
  transcript owns choices keyed by source agent, the durable sequence of the boundary that opened
  the turn (the preceding root `turn_end` or session/backend/clone fence; `start` for the first),
  and optional child activity scope. That key exists before the turn's first durable event, so
  optimistic input never becomes an identity and its durable replacement cannot reset a live
  manual choice; no key adoption step exists. Component rerenders/refetches preserve stable
  choices. A bounded window (phone) whose leading turn's opening boundary has slid out carries
  that turn's key forward by the seqs it previously held; a window first opened mid-turn names it
  `from-<first seq>`, and only a window at the transcript's start leads with `start`.
  Root/child reasoning
  starts open for a new active turn. Live thought choices are keyed per span (turn, child scope and
  span id): a manual close holds for that span's later chunks until explicitly reopened, and a
  later span in the same scope and turn starts open (FS-03.R73). On first observing its root
  terminal boundary, that turn's activity and nested thought/tool disclosure choices reset closed
  once. Subsequent replay, task updates and
  later turn endings cannot reset a manually reopened completed turn. A child terminal outcome
  means normalized terminal `activity_state` (completed/failed/stopped/disconnected), not a child
  `turn_end`; it closes thought/tool detail while retaining the attributed outcome in parent activity;
  a root terminal boundary closes all remaining detail. Permission pause is not terminal.
  Store only user overrides, with at most 256 records per mounted source and no copies of
  transcript text; evict the oldest first. Completed turns start closed, so the reset needs no
  recorded transition: hidden rows unmount and remount closed. Opened-turn choices live in the
  mounted transcript and drop on source change or unmount; live thought choices live beside the
  bounded reasoning spans and drop with them on reconnect, runtime-generation change or when the
  source's last open view closes.
  No localStorage/sessionStorage, server setting, database migration or account preference is added.
- **R103 — Ephemeral thoughts have a stable presentation turn association.** Keep
  TS-01.R35/TS-04.R63's runtime notification and reasoning retention unchanged. At live reasoning
  admission, associate each span with its root turn's presentation key and optional child scope
  only when current active-turn lifecycle and event ordering establish ownership, using the
  generation-fenced root boundary cursor; retain its anchor and existing 50-span/
  64,000-character limits. A later root turn cannot reuse a span across its boundary even if the
  provider repeats a span id. Do not attach a late delta to a completed turn or create a historical
  thought placeholder when ownership is unknown. An ambiguously owned notification may remain
  in the bounded live-only display but never be backfilled into a completed turn's activity.
  A source admits no delta until its transcript read has reconciled (desktop: no read pending;
  phone: stream hydration complete and an exact, non-placeholder window read at or after the
  revision each open window was bumped to on hydration); a delta before that is dropped. Rendering shows a span only while
  its anchor slot still lies in the turn that owned it at admission. A child's span anchored
  before that child's announcement (the phone window can trail the stream) shows at root only
  until the announcement is projected; the shared projection then nests it in that child, so it
  closes with the child's terminal outcome.
  SSE reconnect/generation change still clears thoughts and live choices.
  Thought association and live manual choices are per mounted source;
  route mounts hydrate only currently available reasoning for a demonstrably active turn.
  Reasoning stays outside durable events, API reads, search, annotations and clone/context history.
- **R104 — All chat entries consume one turn contract.** Full agent chat, dashboard
  pane and Archive use the shared projection and existing `TranscriptView` renderer. The phone
  `remote/AgentScreen.tsx` retains its phone composition/permission actions but consumes the same
  projection and disclosure state policy; wire its live reasoning through the existing authenticated
  remote `/api/events` feed and shared bounded reasoning store: `remote/connection.ts` currently
  handles `new_message`, so add a `runtime_activity` handler and clear reasoning/live choices on
  its reconnect/generation boundaries, with the same limits as desktop. Do not introduce a phone-only
  final/turn classifier or new transport. Think Tank attempt activity shown for a live or unfinished attempt (FS-21.R39) reuses the turn
  projection within its existing source-agent/attempt boundary without changing room message
  publication, retention or live reasoning availability. Empty/non-chat activity and unknown
  legacy events remain visible under their existing renderer behavior, not silently discarded.
- **R105 — The disclosure uses Chuck's existing presentation construction.** Add
  a documented `turn-activity` hook with `trigger`/`content` slots and `collapsed`/`expanded` states
  to the versioned contract during implementation; use ordinary subdued text, chevron, semantic
  tokens and existing disclosure/button construction. Each shared turn control exposes its expanded
  state and controls the in-place content regions by stable accessible ids. The open control names
  the close action (**Hide activity**); no activity yields no empty trigger. Completed tool/child/
  thought inspection stays nested and compact with existing capped ancestry. No skin branching,
  new token family, motion dependency or layout animation is required. Preserve bottom-follow;
  when reading older content, anchor on the nearest surviving visible event/control through
  automatic collapse. Focus within hidden content returns to its controlling disclosure. Reuse
  this construction at narrow pane/phone widths and in Core, Sky & Grove and Studio; revealed
  messages retain their original annotation/copy/file targets and supported read-only restrictions.
- **R106 — Closure proves lifecycle and rendered long-chat behavior.** FS-03.A54–A58
  require independently authored interleaved root/child transcripts and real runtime terminal
  scenarios, including manual choices during later deltas, terminal-only/tool-only/no-terminal
  history, optimistic input reconciliation, in-turn Steer, newer-turn completion after old activity
  is reopened, bounded-state eviction, desktop/remote reconnect/generation reset and active
  background controls. Phone tests prove live reasoning admission, bounded rendering and reset
  through its real remote connection path rather than assuming desktop SSE wiring covers it.
  Add focused projection/component tests and rendered fake-ACP desktop/dashboard/archive/phone
  journeys through the working tree's real binary. Run applicable TS-06 closure checks after the
  final implementation edit, including the presentation contract/style audit and embed generation;
  never hand-edit dist. No credentialed provider smoke is added solely for this display change.

- **R107 — Extend the shared Markdown/link seam.** Implement FS-03.R78–R79 through
  `SanitizedMarkdown` and the existing ReactMarkdown + remark-gfm + rehype-sanitize pipeline.
  Retain the sanitizer, URL transform, local-file classifier, stable component map, code and
  Mermaid overrides; do not install a second renderer or enable raw HTML. Allowed HTTP(S) and
  protocol-relative web anchors get native `target="_blank"` and `rel="noopener noreferrer"`;
  keyboard/modifier/middle-click behavior stays native. Local paths remain viewer controls,
  fragments/mail retain current handling and rejected URLs gain no actionable link menu.
  Resolve link actions from the sanitized rendered destination, never reparsed unsanitized input.
  Reuse `PointerContextMenu` and `copyText` for the requested link actions and clipboard errors.
  Detect link targets before annotation handling suppresses the browser menu; on annotation-enabled
  transcripts, compose link actions with the applicable selection/event actions. Shared Markdown
  surfaces without annotations must still expose the link actions to a right-click. Reuse one
  link-action construction path across those surfaces (INV §2/§8). Opening from the menu happens
  synchronously from user activation and provides no opener access. Add no persistence or API.
- **R108 — Table presentation uses existing tokens and semantic markup.** Keep GFM's
  table/thead/tbody/tr/th/td structure and alignment. Extend the existing Markdown presentation
  styles with semantic border and spacing tokens for faint horizontal separators, header boundary
  and increased cell padding. Use contained horizontal overflow for wide tables; any minimal table
  wrapper belongs to the shared renderer, without rebuilding cell content. Cover assistant text,
  the rendered file viewer and phone's shared AssistantText path. Core must work without a skin,
  all literal classes have selectors and any new public hook joins the contract (INV §13).
  No theme framework, new parser, appearance preference, raw values or animation is introduced.
- **R109 — Remove Commands presentation without removing tracking.** Remove Commands
  trigger/content from `ChatPanel` and view/state/query from remote `AgentScreen`; expanded panes
  inherit the shared chat change. Keep remaining view order and conditions. Remove unused
  CommandsTab code only after a tree-wide caller check (INV §10), and adjust affected fixtures
  and assertions without weakening command capture/endpoint tests. Do not change tracked_commands,
  hooks, tool projection, transcript activity, archive counts or HTTP/remote route contracts.
  Chat/phone tab selections are component state, but desktop `initialTab` also accepts `?tab=`.
  Remove commands from its accepted values and map `?tab=commands` to Transcript, never an empty
  content panel. Preserve other valid tab parameters; no browser-storage migration is required.
- **R110 — Closure verifies links, tables and every affected tab surface.** Focused
  tests cover FS-03.A59–A61, FS-05.A23 and FS-20.A14, including annotation/link menu coexistence,
  clipboard failure, dangerous URLs remaining blocked and unchanged file-link classification.
  FS-12.A32 and FS-03.A60 require the working tree's real-browser rendered checks across Core,
  Sky & Grove and Studio at the supported desktop floor, wider desktop and narrow pane, plus
  archive and rendered file viewer. Phone-width checks exercise Core only under FS-20.R16 and
  TS-08.R73. Component tests alone cannot prove spacing,
  separators, actual new-tab navigation or contained overflow. Run the applicable TS-06 closure
  matrix, style/presentation checks and `make embed` after final implementation edits; never edit
  generated dist. No credentialed provider smoke is added for this presentation-only change.

- **R111 — Mobile composition shares Chuck's appearance seam.** FS-20.R43's
  phone layout lives in `styles/features/phone.css` and feature-owned `remote/` composition.
  `remote.css` statically imports the existing finite skin styles after shared construction;
  `.phone-app` stays transparent so the shared `body::before` wallpaper shows through.
  the paired phone applies the same `applyAppearance` allowlist to its `/api/config`
  projection, refreshing while open and retaining Core on missing/unknown/failed configuration.
  R122 adds appearance selection. No theme provider, browser preference, new palette or desktop-shell
  import is added. Shared icons/mark, semantic tokens, Radix dialogs and existing renderers supply
  the reference's construction. Setup and destructive sheets preserve validation, drafts,
  focus trapping and dismissal semantics. Pipeline progress comes from the existing run detail,
  never prototype stage data. Verify all three palettes at phone widths and preserve desktop
  geometry through focused tests, the development matrix and actual remote-entry browser review.
  This supersedes the Core-only phone verification clauses in R110 and FS-12.R60/A32.
  Agent Manage and Files use phone-scoped compact controls. File content is rendered inside
  the selected tracked-file row using the existing single selected-path query. The composer
  has a single panel border enclosing its borderless textbox and bottom-right Send. A sibling row
  above it holds two buttons bordered with the shared keyline/offset shadows: the model opens a
  PhoneSheet over AgentManagement's runtime action; the effort cycles via the existing
  session-config request using the shared runtime-options query. The toolbar owns immediate effort
  changes, while the Manage runtime form stages effort for its runtime switch. Phone-scoped textbox
  focus removes the blue outline without changing other controls' focus styling. Send uses the
  shared icon-primary button and phone touch target.
  PhoneSheet's centered variant applies to New agent; other sheets keep their bottom placement.
  The phone agent header uses the shared detailed ContextBar with the existing agent context
  fields and imported meter styles. Back is icon-only beside the persona eyebrow above the name; a wrapper aligns the
  semantic tablist with a sibling Stop/Resume control rather than adding an action tab.

- **R117 — Phone and desktop share the working indicator.** FS-20.R44 uses
  the same stateless transcript indicator component, existing `.transcript-pending` and
  `.spinner` selectors, and reduced-motion treatment as `TranscriptView`. The phone derives
  visibility from connected, running chat state `busy`, independently of mutation pending state.

- **R112 — The agent-page composition is scoped to the full workspace.** FS-12.R61
  lives in `styles/features/agent.css` under the workspace's `.chat-panel` root, so the shared
  transcript renderers keep their dashboard-pane and phone presentation. `ChatPanel` and
  `ArchiveAgentPage` render the breadcrumb and a bordered card inside the existing workspace root;
  the header keeps `data-slot="header"`/`identity`/`context`, and new parts use implementation
  classes rather than new public hooks. The status label reuses `StateBadge`; the context meter
  is `ContextBar`'s `detailed` layout with the same accessible label. `Composer` gains a toolbar
  that is `display: contents` outside the workspace, so the dashboard composer's geometry is
  unchanged. `AgentStage` (shared by `ChatPanel` and `ArchiveAgentPage`) places the card between
  two slot elements and passes them to `TranscriptView`'s optional `panelSlots`; the file viewer
  and annotation tray render there through React portals, keeping their state and handlers,
  while the dashboard pane, which passes no slots, keeps them in the transcript grid. The stage
  is the `transcript` query container, so the tray takes its docked form beside the card. Empty
  slots take no space. The card is `max(52rem, 80vw)`; the transcript and composer row use a
  `--ad-conversation-inset` of 7.5% per side, so their content stays 85% of the card's width.
  The header uses wrapping flex layout with a flexible identity basis, allowing the context meter
  or archive action to move below the identity when side panels narrow the card. The composer
  toolbar likewise wraps its reference and action groups when necessary; these rules stay scoped
  to the full workspace and preserve the dashboard pane and phone layouts.
  At docked stage widths up to 1280px, the external file viewer uses 34cqi to leave room for the
  narrowed card's runtime controls and readable transcript; wider stages retain the shared viewer width.
  Colors map onto semantic tokens (forest to `--ad-state-done`, coral to
  `--ad-action-primary`, blue tints to `--ad-action-secondary`, attention to
  `--ad-state-waiting`); no token, skin rule, motion or dependency is added. Verify with focused
  tests, the presentation checks, the development matrix and the A33 browser comparison.
- **R113 — The Settings composition stays in the settings feature stylesheet.** FS-12.R62
  lives in `styles/features/settings.css`. Section headings share one feature-owned
  `SettingsHeader` that keeps the existing `config-editor` `data-slot="header"` hook; rows keep
  `data-slot="item"`/`actions`, and new parts use implementation classes rather than new public
  hooks. Appearance previews keep their `data-preview-skin` rules and all four preview slots: the
  `preview-sky` band carries the action bar and signal above three `preview-surface` tiles, so
  skin palettes need no change. Colors map onto semantic tokens
  (selection and positive chips to `--ad-state-done` tints, primary actions to
  `--ad-action-primary`, destructive text to `--ad-state-error`); no token, skin palette, motion
  or dependency is added. Verify with focused tests, the presentation checks, the development
  matrix and the A34 browser comparison.
- **R114 — Room cards stay in the `RoomList` projection.** FS-12.R63 refines R96's reading order
  to title/phase/state → status → goal → roster → scope/judge, with the collective allowance in
  its own budget column; judge state leaves the status line. It lives in `RoomList` and
  `styles/features/think-tank.css`; the list, card and roster keep `data-slot="list"`/`card`/
  `roster` and the card's `data-state` tone, and new parts use implementation classes rather than
  new public hooks. The phase label replaces the `Badge`. Narrow layouts use a container query on
  the list rather than viewport breakpoints, because the section width depends on the shell.
  Colors map onto semantic tokens (accent tints to `--ad-action-secondary`, the live dot to
  `--ad-state-busy`, attention to `--ad-state-waiting`, room tile to `--ad-surface-subtle`); no
  token, skin rule, motion or dependency is added. Verify with focused tests, the presentation
  checks and the A35 browser comparison.
- **R115 — The room-page composition stays in the Think Tank feature.** FS-12.R64 refines R87's
  layout in `ThinkTankPage`, `RoomComposer` and `styles/features/think-tank.css`. The page keeps
  its `data-ui="think-tank"` root, `data-state` phase and the `header`/`goal`/`body`/
  `discussion`/`entry`/`activity`/`status`/`participants`/`files`/`commands`/`composer`/
  `turn-limit` slots, entry `data-variant` and `data-speaker-slot`; new parts use implementation
  classes. `PageHeader` and `Badge` leave the room page; Files/Commands become one Radix dialog
  built like `ConfirmDialog`, centered without a transform so the nested file menu can use
  viewport coordinates inside the dialog. The room tray uses the shared annotation store's
  collapsed flag with the room source key. The composer keeps R97's `composer` construction and
  adds the agent page's `composer-toolbar`/`composer-references` markup with the same caret insert. Model and
  effort come from the existing agent store and are omitted when the agent is not live. Icons
  join `components/ui/icons.tsx`. Colors map onto semantic tokens: speaker tints from R99's
  palette mixed into `--ad-surface-raised`, the user bubble from `--ad-action-secondary`, state
  tones from `--ad-state-*`, the eyebrow from `--ad-state-done`. The live dots are state
  indication with a `prefers-reduced-motion` stop; no token, skin rule or dependency is added.
  Verify with focused tests, the presentation checks and the A36 browser comparison.
- **R116 — The session-card composition stays in `AgentCard`.** FS-12.R65 lives in
  `components/grid/AgentCard`, `ContextBar` and `styles/features/dashboard.css`; the pane's
  transcript and composer rules are scoped to `.dashboard-chat-pane`, so the agent page and phone
  keep theirs. The card keeps `data-ui="agent-card"`, its `data-state`/`data-variant` values and
  the `header`/`identity`/`metadata`/`context`/`preview`/`indicators`/`collapse-control`/
  `chat-pane` slots: `header` is the whole head region (FS-02.R52), and the chevron carries
  `collapse-control` in both directions. The state label reuses `StateBadge` drawn as dot + text;
  `ContextBar`'s existing `compact` state becomes the labelled card row on collapsed and expanded
  cards with the same accessible label and tone variants (low stays neutral; medium/high keep the
  busy/error tones). The visual matrix renders the real `AgentCard` rather than copied markup.
  Icons join `components/ui/icons.tsx`. Colors map onto semantic tokens: state tones from
  `--ad-state-*`, bubble tints from `--ad-action-secondary`, focus from `--ad-action-primary`;
  the project accent leaves agent cards (project cards keep it). No token, skin rule, motion or
  dependency is added. Verify with focused tests, the presentation checks and the A37 browser
  comparison.

- **R118 — Group controls extend the existing feature-owned seams.** One shared
  searchable group picker serves desktop Move/New agent and phone Manage/New agent; its owner
  supplies loaded non-archived agent labels across projects and owns draft/commit/errors. Use
  existing dialog, focus, keyboard and popover conventions with a visible list on opening,
  case-insensitive substring filtering, exact stored-name selection and an explicit create option;
  retain case-sensitive stored label identity. Trim before comparison so a whitespace variant
  cannot create a duplicate label. Empty input offers Ungrouped; reserved names cannot be committed.
  Existing shared NewAgentModal callers preserve their grouping behavior: room deployment
  stays under FS-21.R51 and annotation assignment retains its existing behavior; ordinary New agent
  flow owns the editable picker. No new UI dependency, token layer or motion is added.
  CardGrid uses existing drag sensors and membership mutation, distinguishing section targets from
  sortable cards: cross-group drop changes only identity, leaves persisted flat manual order
  unchanged, then renders normal running-first placement. Same-group drops keep R45/R53 and
  expanded panes remain non-draggable. The destination has a token-based highlight and named
  drop target; the picker remains the keyboard alternative. Only server success commits membership.
  Pointer collision uses the pointer location so a tall dragged card cannot select an adjacent
  section behind the intended header; keyboard drag retains rectangle collision. An empty
  Ungrouped target appears during drag when all agents have named groups.
  A shared pure group projection supplies project membership/counts and defaults to running-first
  order on desktop. The phone orders each group by its latest conversation message timestamp,
  with agent ID breaking ties; desktop stopped cards use the same value (FS-02.R45). Desktop and
  phone event streams deliver state hydration and live updates independently of transcript reads.
  Each stream sends `message_recency` from folded history after hydration, when a chat becomes
  visible, and after a conversation revision, and stamps live `new_message` events with
  `last_message_at`. Recency travels beside, never inside, `state_update.data`; a desktop state
  update keeps the agent's value from the current stream generation, and every hydration starts
  without one. The desktop shared worker retains each visible chat's current value, drops it
  when the agent is removed, archived or no longer a chat, and replays it to a joining tab after
  the hydration marker. Until a
  history result arrives, use the timestamps received since hydration or the latest revision.
  Clear superseded recency at revision, discard superseded reads, and merge current results
  with newer live messages. Serialize transcript scans across phone connections and cancel them on
  disconnect. Committed root user messages and assistant text or images carry live timestamps.
  Pending steers count when accepted. Tool traffic and agent status do not change recency.
  New transcript events record `ts` as fixed-width millisecond UTC RFC 3339, so messages within
  one second order correctly; older whole-second records are read as stored.
  Phone collapse is transient view state and never writes desktop layout.
  Group actions/results remain owned by a mounted project surface after archived rows disappear.
  Reuse semantic tokens and phone/desktop spacing; verify focused interaction tests, style and
  presentation checks, development matrix, and FS-02.A54–A57/FS-20.A17–A18 browser journeys in
  Core, Sky & Grove and Studio. Phone is checked at 390px with 360px/430px long-name cases.

- **R119 — One shared button construction owns the action language.** FS-12.R68 lives in
  `components/primitives.css`: the element baseline `button` is the text-led secondary action,
  and `.ad-button-{primary,secondary,ghost,danger,icon,icon-primary}` (with the `btn-link`/
  `btn-danger` aliases) are its variants. The study's tokens map to semantic values:
  muted foreground → `--ad-text-muted`, foreground → `--ad-text-primary`, secondary surface →
  `--ad-surface-subtle`, warning tone → `--ad-state-error` mixed with text, radius →
  `--ad-radius-small`, ring → the base focus ring. The primary outline and tint are a `::before`
  layer and its arrow a `::after` currentColor mask, so native buttons gain the arrow from a class
  without markup changes; `Button`/`IconButton` emit the same classes. Feature stylesheets keep
  only layout (placement, width, gap) for action buttons and drop fills, borders, shadows, lift
  and highlight; tabs, segmented controls, nav items, rows and menu items keep their own
  feature construction and override the baseline. Touch sizing uses `(pointer: coarse)` and the
  phone entry. The public `--ad-text-inverse` token is retired with the filled primary, its only
  consumer. No new dependency, token or motion is added; verify style/presentation checks,
  existing focused tests and the FS-12.A38 rendered comparison.

- **R120 — Persona choice is Advanced; awareness stays in persona configuration.**
  FS-01.R47 and FS-04.R56–R57 refine R69's New Agent composition. Reuse the single feature-owned
  disclosure, label it **Advanced**, and move the Persona selector there. The visible compact
  summary names **No persona** or the selected custom persona; opening/closing preserves all
  draft values and errors reveal the owning control. Apply the same task flow to desktop global/
  project setup, phone creation and onboarding without introducing another settings panel or
  disclosure preference. Other automation editors retain their established layouts.
  Canonical empty Default is filtered from ordinary persona-management lists and represented
  as No persona in choice/identity presentation; a shared presentation predicate/label helper
  checks the default id, empty text, inherited permissions and awareness on. Occupied customized
  same-id definitions retain ordinary named-persona presentation and never masquerade as No
  persona. API ids/payloads stay the underlying role ids under TS-03.R59.
  Persona create/edit places the existing checkbox construction labelled **Chuck aware agent**
  after its prompt field, checked by default, with the FS-04.R56 help sentence directly beneath
  and associated using the existing accessible description pattern. Use quiet form/hint typography
  and existing semantic tokens; no accent badge, callout, awareness launch control, animation,
  new component framework or dependency. No awareness setting appears in creation's Advanced
  section. Preserve failed drafts and explicit false in the role schema/form submit path.
  Verify focused components and actual keyboard launch/edit journeys in Core, Sky & Grove and
  Studio at the desktop floor and phone widths; source inspection is not rendered acceptance.

- **R121 — Phone row actions reuse the phone management controls.** FS-20.R48
  uses the existing PhoneSheet and confirmations and renders the same rename, group and runtime
  forms as Manage. Keep the current remote route restrictions. A 500ms single-touch timer cancels
  after movement over 10px, scrolling, touch end/cancel and unmount; a completed press suppresses
  its synthetic click. Prevent native text selection/callout on agent rows. FS-20.R47 uses page-local
  project/group choices capped at 256 most recently changed identities, with no layout write.

- **R122 — Mobile draft and theme parity reuses existing owners.** The phone
  composer uses `components/chat/drafts.ts`, including revision checks before accepted-send
  cleanup, and the phone deleted-agent event discards that agent's draft. This phone offers
  a labelled Theme select using the existing finite appearance ids and shared `/api/config`
  preference. Its successful mutation updates the `phone-appearance` query projection consumed
  by the shell; failures preserve the previous projection and surface an error. No phone-local
  appearance preference or second draft store is introduced.

### 2.13 Chat attachment presentation

- **R123 (implemented 2026-10-13) — Extend shared chat owners for attachment composition and viewing.**
  Folder drops use the same shared admission hook on desktop and phone. Snapshot directory
  entries synchronously during drop. Each composer holds up to 20 dropped candidates including
  the active item, reads one at a time and admits it before preparing the next. Validate the
  generated attachment name against host rules before producing the store-only UTF-8 ZIP.
  Reject a failed folder as a whole; do not extract archives on the host.
  FS-03.R81–R86 extends the existing Composer, transcript reducer, SanitizedMarkdown and phone
  composer integration rather than creating parallel chat implementations. One feature-owned
  attachment draft model tracks ordered browser Blob values and exact text revision per agent.
  Browser persistence stores blobs in IndexedDB alongside an attachment-only/combined
  draft identity participating in R36's existing 20-draft recency bound; it preserves legacy text
  drafts without a destructive migration. Removed, sent or evicted revisions release unowned
  blobs; failure preserves the submitted draft for recovery without replacing newer edits.
  Storage/quota failure keeps the in-memory draft usable and visibly explains that attachment
  persistence failed. Upload starts only on Send/Steer; browser site-data removal deletes drafts.
  Drafts do not synchronize between devices. Send captures an immutable revision and stable request
  id; accepted response, held state and streamed event reconcile one message. A held attachment
  returned by the host is recoverable even when the original browser draft was already cleared.
  A newer draft prevents automatic restoration over it; offer explicit recovery of the older one.

  Add a quiet attachment strip above composer text, keeping Send the primary action and `@`/`#`
  in their existing roles. Thumbnails preserve aspect ratio within a 72px square desktop box and
  a 64px phone box; names and Remove remain accessible. The strip wraps/scrolls locally, never
  widens chat. Add file-only drop feedback over the composer, suppressing default navigation only
  for handled file drops; text selection, ordinary paste and surrounding drag behavior survive.
  Native browser picker cancellation changes nothing; pasting mixed image/text retains available
  plain text once without duplicate image items. One shared existing dialog primitive owns the
  viewport-fitted image modal, focus trap, Escape/backdrop Close and focus restoration. Keep the
  image as its focal point; no editor, carousel, zoom subsystem or new animation is introduced.
  Loading/error and pending/held delivery states use existing tokens and product vocabulary.
  Presentation remains a leaf, uses existing appearance contracts, and meets phone target sizing.
  Extend the one Markdown image override and shared event reducer for both replay and live content;
  URI-only local images stay actionable placeholders until explicitly opened. Verify all three
  desktop appearances, phone, archive, root/child/tool images, long filenames and newer-draft races
  under FS-03.A62–A65. Provider capability is never inferred from thumbnail display.

- **R124 — The projects-home composition stays in `ProjectDashboard`.** FS-12.R69 lives in
  `features/dashboard/ProjectDashboard` and `styles/features/dashboard.css`. Per-state counts
  are derived in the component from the shared `deriveDashboardProjects` projection's agents; the
  phone keeps that projection's `stateSummary`. State dots are feature classes mapped onto
  `--ad-state-*`; no presentation hook, contract state or inline style is added (the project
  accent stays the one existing `--ad-project-accent` exception). The unused
  `--ad-shadow-project-edge` core token is removed. No skin rule, motion or dependency is added.
  `ui/scripts/projects-render.mjs` renders the stubbed page in every appearance at 1024px and
  1440px for A39.
- **R125 — Phone scroll memory is one bounded, page-lifetime module.** FS-20.R54 lives in
  `remote/scrollMemory`: a module-level map keyed by route path, capped at 50 entries with the
  least recently saved evicted, never persisted. Non-chat routes store window `scrollY` and
  `PhoneApp` restores it in a layout effect when the path changes; history scroll restoration is
  manual. A page whose revision-keyed queries reload empty is shorter than the saved position, so
  the target is re-applied on each DOM change until reached; meanwhile the clamped position is not
  saved, and any other scroll position ends the restore and is saved. The agent screen stores the `data-place` key (the row's own React key) of the first
  message row below the sticky header plus its offset, or an at-newest flag, and restores once
  per mount after the first non-placeholder transcript renders; a missing key falls back to the
  top of the loaded list. Restoration never triggers older-history loading by itself.

- **R126 — Compact Think Tank chat navigation reuses existing presentation.**
  FS-21.R57 replaces only R98's full-goal/explanatory-tab composition. Keep `ThinkTankTab` and
  its existing `useAgentThinkTanks` query as the owner; derive other-member links from `roster`
  and active emphasis from running `active_attempts` by agent id. Reuse `agentConversationPath`,
  `thinkTankPath` and `roomTitle`; no new endpoint, store, persisted selection or polling loop.
  Render semantic router links with the existing shared button classes/construction and tokens,
  never nested anchors/buttons or a button click handler pretending to navigate. The current
  `Button` is button-only; reuse its CSS construction rather than extending its API solely for
  this view. Feature-owned layout in `think-tank.css` wraps links with shared spacing and radius,
  without nested cards, a full roster table or first-row separators. The room-title link leads
  each group; member links share one quiet secondary treatment. Active links use a modest existing
  semantic surface/shadow and font-weight increase, with accessible active-turn text; do not use
  lifecycle status colors, hover-only emphasis, animation, positional movement or a new token
  system. Retain shared focus/hover affordances and truthful deleted-member/read feedback.
  Verify FS-21.A40 in all three appearances, using the shared style/contract checks and a real
  rendered view; source review alone cannot close visual acceptance. No phone room UI is added.

### 2.14 Resizable file reader and focused reading

The shared reader formats complete valid JSON for display only, retaining exact Source text and
source line numbers for citations and annotations. Formatted JSON has no source-line annotation
mapping; whitespace-only formatting preserves literal numbers and escapes, falls back to Source
above 128 nesting levels or 2,097,152 UTF-16 code units of input or formatted text, and retains its scroll offset across display
changes. Supported image payloads use host-validated bytes and an owned Blob URL, revoked when the
snapshot changes or unmounts; previews fit the document width and preserve aspect ratio. Code
surfaces use content width bounded by the reader, with local horizontal scrolling. The existing
Markdown offer/claim context-menu seam composes Copy path with annotation actions, resolving
rendered-document-relative file targets through `resolveFromFile` before opening or copying.

- **R127 — Extend the existing workspace and retain one read owner.**
  FS-03.R92–R97 extends `AgentStage`, `TranscriptView`, `FileViewer` and `AnnotationTray` on live
  and archived desktop agent pages. A feature-owned reader workspace under `TranscriptView`
  keeps the file controller and layout state mounted across adjacent/focused presentation changes;
  the route's `file`/`fileLine` values remain the sole open-file identity. Split the existing
  `FileViewer` state from its view only as needed to share that controller; its existing export
  remains usable by `ThinkTankPage`, including the `load` callback. Both presentations use one
  view and one set of read/selection handlers, not parallel reader implementations. Keep the
  existing read token and normalized-path publication guard; invalidate outstanding reads when
  the file closes or its source changes. Only opening/replacing a file and explicit Reload
  initiate reads. Closing releases the current snapshot; layout state survives until the
  workspace unmounts. Source change/unmount drops it all. No global map, new storage key, query
  cache, polling, endpoint, wire field or persistence migration is introduced (INV §1/§2/§16).

- **R128 — The workspace owns bounded proportions and accessible dividers.**
  Replace only R53/R57/R112's automatic width allocation and no-measurement clauses for the
  full desktop agent workspace. Use the existing `AgentStage` slots and one feature-owned
  allocation calculation for file, conversation and annotations. Keep requested file share
  separately from the currently clamped widths, initially 50% of the space remaining after
  a docked tray; the tray initially requests its existing `min(30cqi, 460px)` width. Useful
  minimums are 320px for the file, 360px for the conversation and 280px for an expanded tray.
  Subtract actual separator/gap widths before allocation, counting the separators that the
  resulting allocation shows rather than those currently mounted, so docking cannot undo itself.
  A collapsed tray uses its existing strip width. Dock an expanded tray only when those minimums
  fit beside its own separator; otherwise constrain its
  existing overlay to the conversation card's box, leaving the reader unobscured. Use the card's
  height so short transcript regions can still show the header, recipient controls and actions.
  A workspace narrower than the two reading minimums uses a clamped adjacent split with contained content and the
  explicit Focus file escape; the supported desktop floor remains 1024px. The phone and dashboard
  pane retain their existing layouts and do not acquire these dividers.

  One workspace `ResizeObserver` supplies available width; no observer per paragraph or draft
  participates in allocation. Keep two requested values, not copies of every pane width;
  collapse, constrained resize and window narrowing must not overwrite a user's requested
  split. Pointer capture handles dragging and cancellation; release capture/listeners on cancel
  or unmount. Each divider is a named focusable `role="separator"` with vertical orientation,
  `aria-controls` and truthful current/min/max values. Left/Right move the separator in the
  indicated physical direction, Shift increases the step, and Home or double-click resets its
  allocation. Focus remains on the divider at a limit. Register the exact layout-owner file's
  inline custom-property assignment in `presentation-exceptions.json`; it may set only measured
  allocation values. Colors, spacing, radii and other static presentation stay in CSS/tokens.

- **R129 — Focus uses existing Radix dialog behavior and the same tray controller.**
  Use the installed `@radix-ui/react-dialog` with the shared `dialog` overlay/content hooks and
  stylesheet construction already used by image viewing. Focus is local boolean state, not a
  route or history entry. Leave the transcript, composer and read/tray controllers mounted.
  Render the controlled reader and the one shared tray either in adjacent slots or within
  dialog content, never as two active copies. Move the existing tray's transient delivery state
  above that presentation branch: target, recipient, pending request, error, launch dialog and
  already-launched recipient identity survive focus/return. Keep `annotationStore` authoritative
  for drafts/instructions and its existing collapsed flag, expiry and cap; do not introduce
  another annotation store or turn layout changes into collapse-preference writes. Narrow focus
  uses a local count/reveal control for the same tray. Sending/discarding the last draft leaves
  the reader open and returns its space. New agent still uses the existing `NewAgentModal`.

  File/annotation/web-link menus opened in focus must mount inside its dialog content. Extend
  the existing `PointerContextMenu` portal destination through a narrowly scoped optional React
  context, defaulting to its current `document.body` destination outside focus; nested Markdown
  link menus inherit the same destination. This supersedes R57's no-context clause solely for
  menu placement; open-file identity remains route-owned. Preserve viewport clamping and ensure
  transformed dialog ancestors do not alter its coordinate space. An open inner menu/dialog
  consumes Escape before the file dialog, and interacting with a menu must not trigger backdrop
  dismissal. Use Radix focus trapping/background inertness and close autofocus, returning to
  Focus file or the conversation when its trigger no longer exists. Include the annotation
  New agent launch/delivery/failure path in nested-dialog verification. Do not force-mount an
  inactive modal over the adjacent workspace or implement a second focus-trap system.

- **R130 — Reading continuity is bounded to the current document.**
  Retain one loaded `FileContent`/read timestamp and one position per Rendered/Source mode for
  the current file. Before presentation/width changes, capture the first visible source line
  or rendered top-level block and its viewport offset; restore that location after reflow,
  clamping if needed. Block identity is derived from the already-rendered document, with no
  second Markdown parser or cross-file position cache. A new file resets the two positions;
  publishing its normalized path does not. Explicit new line navigation takes priority over
  stored position and uses the existing line marker. Reload replaces the snapshot and safely
  clamps its position; stale replies cannot resurrect a closed/replaced file. Preserve the
  transcript's existing at-bottom flag and visible `data-seq`/`data-turn` anchor during reflow:
  followers continue following, while a reader above the tail remains at the same content.
  Restoration must not itself flip follow state or fight later user scrolling. Layout switches
  do not change composer ownership, durable events or point-in-time annotation excerpts.

- **R131 — Readable Markdown extends the shared sanitized renderer.**
  Keep `SanitizedMarkdown`, `CodeBlock` and Mermaid as the only existing rendering paths.
  Apply the paragraph/list/heading/blockquote rhythm and ordinary chat body size to the
  file-reader content without importing assistant-bubble chrome. Prose in focus is centered
  and capped at 76ch; technical blocks may use the full allocated width. All shrinkable layout
  tracks and children have a zero intrinsic minimum; prose, inline code and paths wrap, while
  tables and source lines retain local horizontal scrolling. FS-03.R145 supersedes the
  language-tagged fence default: extend the shared sanitized Markdown pre override with one
  block wrapper owning local wrap state and Copy controls, reusing CodeBlock and copyText.
  Keep the component map stable across streaming and leave raw source-file rendering unchanged.
  In the reader and assistant messages, exclude code inside pre from inline styling.
  Soft-wrap untagged blocks even within long tokens without altering source whitespace.
  Bound diagram dimensions
  through the existing renderer rules. Reflow the header without hiding actions and retain
  access to the full path. Keep all authored labels, accessible names and messages intentional
  English (FS-03.R97), and reuse repository icons instead of arbitrary text glyphs. Do not
  modify source text, normalize away Unicode, alter sanitization/link handling, load new remote
  assets, or change R64 read authority. FS-03.R144 supersedes the 512 KiB read bound.
  Above 512 KiB bypass Prism for source and Markdown code fences. Group plain source lines
  into at most 2,048 blocks plus citation splits. Above 200,000 lines show at most 200,000
  lines per page and number block starts and the isolated cited line to bound layout and
  gutter memory. Use the existing source reading anchor to restore the page, and resolve
  citations against absolute file lines. Shared document
  styling reaches the existing room viewer; resize/focus orchestration does not.

- **R132 — Presentation and verification extend existing contracts.**
  Add `docked`/`focused` variants to the existing `file-viewer` hook and register one
  `workspace-divider` hook with file/conversation and annotation/conversation variants; retain
  the reader's loading/loaded/error states and the tray's existing expanded/collapsed meanings.
  Core, Sky & Grove and Studio inherit the same structure through existing semantic tokens.
  No new skin, panel framework, resize dependency, motion library or layout animation is added.
  Extend the deterministic development matrix for both reading forms and the three-column,
  collapsed and constrained-overlay states. Focused tests cover allocation limits/reset,
  request counts/stale reads, mode/scroll state, tray delivery continuity, nested menus/dialogs,
  English copy and unchanged Unicode content under FS-03.A71–A75. Real-browser checks cover
  pointer/keyboard resizing, focus/return, actual overflow and source/Markdown selection in live
  and archived chat at 1024px, 1440px and wider widths in every desktop appearance, plus the
  shared room viewer and unchanged dashboard/phone navigation. Test delayed diagram growth,
  loading/refusal/partial results and streaming transcript reflow. Source or jsdom checks alone
  cannot close the rendered items. Implementation closure follows TS-06.R3–R6 and [completion checks](../../features/CHECKS.md);
  generated `internal/server/ui/dist` is never edited directly.

### 2.15 Phone annotation parity

- **R133 — Touch capture shares the existing anchor builders.** FS-13.R28 extends
  `remote/AgentScreen`'s eligible event rows and tracked-file preview, retaining `DiffBlock`'s
  line-number selection. Move the small event eligibility, within-event selection and event-draft
  builders currently in `TranscriptView` into a shared annotation helper used by both entries;
  reuse `AnnotationDraft`, `clipAnnotationExcerpt` and `annotationAnchor`. On an eligible event
  other than a user or assistant text bubble, a quiet, labelled **Annotate** action must be
  reachable by touch and keyboard without hover or right-click. It captures that event's non-empty
  selection, otherwise its whole-event draft, before action focus can collapse the selection.
  Text bubbles offer only the selection pencil below and no whole-event capture. Text spanning
  different events is not a valid selected excerpt. Keep browser-native long-press selection, link taps and scrolling; add no
  competing long-press gesture or blanket prevention of touch/context-menu defaults.
  The phone conversation observes the browser selection once and shows a viewport-fixed pencil
  for an eligible event selection. Snapshot the excerpt on press before touch can clear it.
  The pencil leaves with the selection, so capture first focuses the captured event without
  scrolling; that event is the tray's focus return target.

  Extend the shared file-reader capture seam for the same explicit touch action. Use
  `FileViewerView`/`useFileReader` in the existing selected tracked-file row with its bounded
  `getFileContent` loader; retain the original tracked-path request key independently from the
  normalized response path shown and captured. Source mode uses `CodeBlock`'s `data-file-line`
  mapping; Rendered Markdown uses the same sanitization and path-only capture as R80. Factor the
  existing valid-selection-to-draft mapping once for mouse and touch rather than deriving line
  offsets from a second plain-text renderer. File capture requires a non-empty selection wholly
  inside the loaded snapshot; loading/error/refusal states and whole-file capture offer no action.
  Closing/reloading/replacing the preview cannot rewrite captured drafts. Opening another file
  still uses the Files list; no arbitrary-path navigation or automatic file-link reads are enabled.
- **R134 — One phone tray owner survives tab and sheet changes.** Keep the source-scoped
  annotation draft store and transient delivery owner above the Chat/Files tab branches in
  `AgentScreen`; do not mount a second tray/controller in the file preview. Each tab exposes a
  pending-count button that opens one existing `PhoneSheet`, and successful capture opens that
  sheet at the new instruction. Its header names the count and offers Close/Discard; its body
  scrolls the anchored excerpts, editable instructions and optional overall instruction; its
  footer contains targets, recipient, error and send. Bound the sheet to the usable phone viewport
  with safe-area/keyboard clearance and local overflow, keeping controls reachable at 360–430px.
  Closing the sheet or switching tabs preserves drafts, overall text, target, launched-recipient
  identity and in-flight delivery; return focus to the trigger, or to the captured event when the
  trigger was the transient selection pencil, without scrolling, and retain transcript/file
  reading position. A source change clears transient selection/menu/launch state and prevents a late
  callback from mutating another source. R3/R16 of FS-13 continue to own draft retention; sheet
  openness does not persist or change the desktop's stored dock-collapse flag.
- **R135 — Desktop and phone share annotation delivery orchestration.** Extend/factor
  the existing `useAnnotationDelivery` rather than adding another validation/send/retry state
  machine. Let each entry supply its hydrated source/recipient projection and availability; the
  desktop wrapper keeps `useAgentStore`, and the phone wrapper keeps `useConnection` and its
  connected gate. Preserve one `annotationBatch` builder and the existing API client. Selection of
  an unavailable current target falls back to another running chat agent or New agent as under
  FS-13.R15; server-side current-idle/recipient checks remain authoritative and errors stay visible.

  New agent runs `validateAnnotations` before opening launch. Reuse the phone New agent form
  currently in `ProjectScreen`, extending its props for source persona/project initial values,
  an optional existing-project chooser from the already allowed `/api/projects` projection, and
  a launch-result callback instead of immediate navigation. Offer only active configured projects;
  preserve entered choices through launch refusal. Ordinary
  project-page creation keeps its fixed project and normal navigation. Reuse its configured runtime
  options, persona/name/group controls and centered `PhoneSheet`; do not import the desktop's
  unrestricted backend/config queries or terminal interface controls. Cancelling restores the tray;
  launch refusal retains entered values. A successful launch records its agent id in the existing
  source delivery owner before attempting delivery; failure retains that id and retries mail to it
  without relaunch. After delivery acknowledgement, clear the batch and invoke an explicit
  source-owned success callback to navigate to the new agent; the launch callback never navigates.
  Offline/recovery state disables new mutations and never replays them automatically. In-flight
  sending prevents edits/discard or a second send from changing the submitted batch.
  Acknowledgement removes only the submitted draft snapshot (and the overall instruction), so a
  capture made during the send survives. The phone launch sheet ignores Close/Escape/Cancel while
  `NewAgentForm` reports a pending launch. Launch and delivery callbacks are bound to the source
  owner that rendered them: a source change or owner unmount drops a late launch result without
  sending, and suppresses a late delivery's state updates and navigation while still clearing the
  acknowledged snapshot.
- **R136 — Phone replay and verification use the same annotation contract.** Add
  `annotation` handling to the phone event renderer using the existing `AnnotationCard`, with
  phone-scoped wrapping/overflow rules. The shared transcript reducer continues suppressing the
  immediately paired self-targeted machine prompt under R54, including the legacy sentinel;
  rendering a card never adds another draft. No event/wire/index/storage migration is added.
  Keep presentation in `phone.css` using existing semantic tokens, button targets, PhoneSheet and
  registered hooks, with no skin-specific behavior, new dependency, desktop layout changes or
  decorative motion. Cover FS-13.A19–A21 and FS-20.A27 with selection ranges, request bodies,
  preflight-before-launch ordering, failures, live/replayed server-shaped cards and Mac regressions.
  Actual phone-entry browser checks at 360/390/430px in all three appearances exercise native
  selection, dense batches, long paths, keyboard clearance, tab/focus return and delivery. Device
  selection/keyboard gates remain separate from emulated browser proof. Run applicable TS-06
  closure, style/presentation checks and `make embed` after implementation, never editing dist.

### 2.16 Breadcrumb sibling-agent switching

- **R137 — Siblings are a pure projection of the hydrated agent store.** FS-03.R98's
  entries come from one pure helper over `useAgentStore`'s `agents` record and the current agent
  id: same `project`, not `archived`, and `running` or current. Use the grid's stored card
  positions, group order and stable fallback for unplaced agents (FS-02.R45/R78, INV §2).
  Desktop startup seeds the positions through the existing layout read, shared with a grid
  opening at the same time. Factor the “first five, current replaces the fifth, the rest overflow”
  cap that `deriveActiveProjects` already
  implements into one shared helper used by both the project links and the siblings (INV §2).
  `ChatPanel` subscribes through a narrow selector with shallow equality over each entry's id,
  name and state so streaming and context updates for unrelated fields do not re-render the
  page. The sibling selector performs no fetch or write. An empty or not-yet-hydrated
  agent store yields the unchanged breadcrumb.
- **R138 — The breadcrumb renders siblings through existing seams.** `AgentBreadcrumb`
  gains an optional sibling list; `ArchiveAgentPage` passes none and keeps R61's path text. Other
  entries are router `Link`s to `agentConversationPath(id)` — the route the dashboard card opens,
  without carrying the current page's file-viewer query; the current entry is a non-link with
  `aria-current="page"`. Each mini card reuses the header's `agent-monogram` tile and state-dot
  classes at a smaller size rather than a new state palette. The `+n` disclosure is factored out of
  `ProjectNav` (count label, keyboard-accessible menu, outside-pointer and Escape dismissal, and
  closing when the route's agent changes, INV §1) and shared by both navs. Because a sibling link
  keeps the same route element, `ChatPanel` keys its agent page on the route id so tab, staged
  runtime choice and other agent-local panel state start fresh for each agent (INV §1). The
  overflow menu aligns to the `+n` control's right edge so it opens inside the viewport. Styles live in
  `features/agent.css` with existing semantic tokens; no public `data-ui` hook, skin state,
  dependency or motion is added, and every new literal class has a selector (INV §13). Width
  safety is CSS-only (truncation, no wrap); presentation does not measure available width. Cover
  FS-03.A76 with helper unit tests (membership, order stability, current-stopped, cap) and
  `ChatPanel`/breadcrumb component tests including live join/leave and keyboard overflow, and
  FS-12.A40 with a real-browser pass using `fakeacp` agents at 1024px and 1440px in all three
  appearances. Run TS-06 UI closure, style/presentation checks and `make embed`; never edit dist.

- **R139 — Project-first controls reuse existing state and mutations.** For
  FS-02.R80–R82, filter group labels by explicit target project through one shared helper and
  update GroupPicker's existing draft/keyboard handling; reset the group on project change.
  Preserve launch/identity APIs, validation and server error handling. Extend existing layout
  storage/GET/PUT with optional `projectGroups[project][label] = {collapsed: boolean}`; retain
  legacy `groups` as the initial fallback, writing only the selected project's override.
  Round-trip overrides without changing order/density/expanded panes; missing maps mean no
  overrides. Phone retains its existing project-keyed state. FS-13.R34/FS-21.R58 use local,
  initially false Include other projects state over existing eligible lists, not new endpoints
  or authorization rules. This supersedes R118's global suggestions/explicit create requirement.
  Verify the cited acceptance criteria with focused tests and one two-project browser pass.

### 2.18 Persistent file-viewer tabs

- **R140 — One feature-owned tab model serves all existing reader surfaces.**
  Implement FS-03.R101–R106, FS-20.R56 and FS-21.R59 with a shared typed tab reducer/controller,
  identity helper and storage codec beside the existing file reader, not separate room/phone
  implementations. An owner is a tagged conversation or room id; desktop live/archive share the
  conversation owner, while the phone uses its own origin's saved state. A descriptor has a stable
  tab id, path, optional cited line, room source id when applicable, selected display mode and
  bounded Rendered/Formatted/Source reading anchors. The owner record carries ordered tabs and
  active id. Canonical identity is `(owner kind, owner id, room source_id when applicable,
  normalized path)`. Identity compares normalized path spelling within the owner/read source; retain room
  `source_id`, not a participant display name or current agent selection. Keep the originating
  tracked-path request spelling on phone: TS-13.R22 requires a byte-equal tracked path. Resolve
  nested relative links through existing `resolveFromFile` before admission. Aliases need no new
  filesystem identity endpoint. Duplicate admission selects the existing tab; a new citation
  becomes a one-shot navigation command rather than resetting the scroll on every activation.
  This supersedes R127/R129's sole-route identity and no-global-descriptor-map restrictions only.
- **R141 — Browser persistence contains descriptors, never file snapshots.** Use
  one versioned, feature-owned `localStorage` record (`chuck.file-tabs.v1`) with a shared codec and
  in-document subscription path. Persist owner records, order, active id, modes and per-mode
  reading anchors, excluding bytes, rendered DOM, Blob URLs, read timestamps, errors, loading
  promises, focus/divider state and annotations. Validate version, owner/source shape, unique tab
  ids, mode enum, positive source lines and finite bounded anchors before use; invalid records
  cannot supply a loader or override source authorization. Unknown versions/corruption report
  recovery feedback and fall back to an empty in-memory set without breaking the conversation.
  Storage read/write/quota failures produce one deduplicated notice explaining that changes may
  reset after closing/reloading; operations remain usable within the in-memory limits. Persist
  membership/order/selection/mode changes promptly; coalesce scroll writes and flush the current
  anchor on tab switch and route teardown. Release the descriptor when closed and the owner on
  an authoritative conversation/room deletion, never on a filtered list, stop, archive or room
  completion. No TTL or LRU deletion. Reload/route remount restores descriptors, then lazily reads
  the active tab with current authority. Other browser windows may restore the same saved state;
  live cross-window synchronization/merge is excluded, with the last successful save authoritative.
- **R142 — Per-tab read ownership extends the current hook.** Keep `useFileReader`
  and `FileViewerView` as the shared read/render path, with one stable keyed reader host per tab
  visited during a mounted workspace. Initialize that host's mode/anchors from its descriptor and
  capture them before switching. Restored inactive tabs have no read host until selected. Hosts
  retain snapshots while another tab is selected; only the active view renders. Adjacent/focused
  presentations share these hosts, the same annotation owner and one active view. Preserve the
  existing read token; bind completion, failure and normalized-path callbacks to owner, tab id,
  immutable source and mount/read generation. Closing, source change or unmount invalidates work;
  stale replies cannot change another tab, URL, selection or stored descriptor. Normalization
  updates the initiating tab, not the active tab. If normalization finds a duplicate, keep the
  existing matching tab's identity/state, merge away the newly resolved duplicate, and select the
  existing tab only if the duplicate was active. No normalization-only reread is introduced.
  Closing/unmount drops snapshots and revokes their Blob URLs through existing cleanup. Leaving
  a workspace drops all read hosts; returning rereads lazily rather than persisting file bytes.
  Layout changes and switching loaded tabs do not read. Reload replaces only its tab's snapshot
  and clamps anchors; the annotation store retains point-in-time drafts under its own contract.
- **R143 — Existing routes project the active tab without owning the set.** Adapt
  `ChatPanel`, `ArchiveAgentPage`, `ReaderWorkspace` and `ThinkTankPage` to the shared controller.
  Accept the existing desktop `file`/`fileLine` and room `file`/`source`/`line` query keys; preserve
  unrelated query state. On mount an explicit target opens/selects before saved active-state
  restoration. Without one, restore the saved active tab and replace the current address with
  its projection. First explicit open from a closed reader pushes one entry; further open/select,
  normalization and active-tab closure replace its projection, while reorder changes no URL.
  Closing the last tab clears only reader query keys and deletes the empty saved owner record.
  A same-owner POP to a file-free address hides the reader without deleting saved tabs or
  immediately rewriting the URL; distinguish POP from initial mount so restoration cannot fight
  Back. The hidden flag belongs to that route instance, is cleared on leaving the owner, and
  does not suppress restoration on a fresh owner mount or non-POP navigation without a target.
  Forward/explicit targets still request an open. Room source is required in a file URL; missing
  or unavailable sources show an error rather than borrowing another participant's context.
  Focus state remains transient and adds no history. Dashboard entry keeps its full-page route.
  On phone, `AgentScreen` adapts its existing Files entry/loader to the same controller and
  renders one tabbed reader in TS-13.R22's full-screen dialog. Files rows and transcript file
  links open it; entering Files opens the saved active tab directly, while Chat entry never
  does. Tabs add no phone route/query scheme. All requests still use TS-13.R22's filtered read; nested links never use
  desktop/room fallback. Wire the phone's explicit `onOpenFile` callback to validate nested
  targets against that agent's tracked-file list before admission, reporting refusal visibly;
  server-side TS-13.R22 remains authoritative for every resulting read. Room reads keep the
  retained-source loader under TS-14.R12. The room docks its reader beside the room on desktop,
  with independent scrolling and the discussion reference in view. Room routes
  remain outside the phone allowlist. No server/wire/storage migration is required.
- **R144 — Admission and read work are bounded without eviction.** Enforce
  FS-03.R105's 50-per-owner/500-total caps before adding a descriptor or initiating its read.
  Bound the serialized record to 2 MiB of UTF-16 storage (1,048,576 code units), checking raw
  length before parse and encoded size before save; over-budget saved input is rejected with
  feedback, and new admission that exceeds the byte budget is refused without evicting tabs.
  Decoding validates counts before constructing reader hosts. Snapshots use existing per-read
  file/image limits, live only for visited tabs in the mounted owner and never enter a global
  content cache. At most four loads per mounted owner may be outstanding, including stale ones;
  pending work is one latest open/reload intent per admitted tab, not an unbounded request queue.
  When all slots are occupied, the selected tab displays loading and waits on its existing
  intent; it does not admit another tab or issue a duplicate request. Serve selected work first,
  dropping unstarted activation-only intents for tabs no longer selected.
  Only selected or explicitly reloaded tabs initiate work; no restoration fan-out, file watching,
  polling or prefetch. Repeated Reload coalesces while pending. Closing/unmount discards pending
  intents and releases settled payloads; existing generation guards discard stale responses.
- **R145 — Tab presentation and evidence extend existing seams.** Use existing
  semantic tokens, feature CSS, icons and installed drag primitives, without a new dependency,
  theme provider or motion library. R198 supersedes the desktop Move buttons and instant selection
  below. Keep document content dominant: one compact horizontal strip,
  active indication beyond color, path/source disclosure, named Close and Move left/right actions,
  contained overflow and active-tab reveal. Desktop focus shares the strip; phone uses touch-sized
  controls and horizontal scrolling without page overflow. Use tablist/tab/panel semantics and
  roving keyboard focus; keep Close outside a nested tab button and restore focus to the selected
  neighbor or Files/conversation on final closure. Reuse drag activation distance and cancellation
  to distinguish a click/scroll from reorder; native touch scrolling remains possible. Reordering
  has brief spatial feedback only where useful, respecting reduced motion; ordinary selection is
  instant. Existing sanitized Markdown/JSON/image rendering and annotation handlers stay shared.
  Extend FS-03.A80–A82, FS-20.A28 and FS-21.A42 with independent storage/history/count/read oracles,
  stale completions, source isolation, failure states and actual rendered overflow/focus/drag.
  Browser proof covers live/archive/focus/rooms at 1024px and 1440px and phone Files at
  360/390/430px in all three appearances. Actual phone touch/reconnect remains a separate gate.
  Implementation closure follows TS-06.R3–R6: spec checks, focused/full UI evidence, applicable
  remote filter/room-loader integration checks, presentation checks and `make embed`. Never edit
  generated `internal/server/ui/dist` directly.
- **R146 — Running background work is a composer-side indicator.** FS-03.R107
  replaces R59's tail `task-list` slot. `TranscriptView` stops rendering `BackgroundTaskList`, so
  live, dashboard-pane and archive transcripts show no list. A `RunningTasks` indicator beside the
  desktop composer, shared by the full agent screen and dashboard chat pane (INV §2), derives its
  rows from `collectTasks` filtered to `running`. Fenced tasks are therefore excluded, and no
  second lifecycle fold is added. It renders only while the agent is running. A stopped or crashed
  agent's transcript can still end with unfinished `running` lifecycle, which must never read as
  live work. It orders rows by announcement and computes elapsed time from the
  running event's `ts`. Its popover reuses `TaskRow`'s Stop/stopping/error behavior and existing
  popover/focus primitives. Selecting a row scrolls to and focuses the related tool-call row.
  `markBackgrounded` and the tool-call label stay unchanged; row names come from R147's
  `toolLine` label. The Antigravity phone composer shares the indicator and uses the
  live generation when Stop is available (FS-09.R96, TS-13.R35). `AgentCard` shows
  FS-02.R83's count from the agent state's `background_running`,
  desktop only. Hooks: `runtime-activity` keeps the `task` slot and replaces `task-list` with
  `running-indicator`. No new dependency, token family or entrance motion is added. Proof:
  FS-03.A83 and FS-02.A64 component tests, plus a 1024px/1440px desktop and dashboard-pane render
  check in Core and Sky & Grove.
- **R147 — One pure tool-line helper owns every tool summary.** FS-03.R108 is a
  presentation change over unchanged durable events.

  **Helper.** A pure `toolLine(call, result?)` in `ui/src/components/chat/` returns
  `{label, state, reason?}`.
  - The label reads, in order, a non-empty string `args.description`, then the program name for
    a command call, then the path-shortened title, then the name, then `Used a tool`.
  - A call is a command when its args carry a string `command`, or when its name is a known
    shell tool (`execute`, `exec_command`, `Bash`) and it has no title. Codex titles a file
    read made through `exec_command` by the file (`Read file '…/SKILL.md'`) with no command,
    so that call keeps its path-shortened title; a pending Claude call keeps `Terminal` until
    its input update arrives.
  - The program name comes from a small tokenizer, not a shell parser: take the first segment
    before `&&`, `||`, `;` or `|`; drop leading `cd …` segments, `NAME=value` words and
    `sudo`/`env`/`time`/`nohup`; keep the basename of the first remaining word. Any doubt yields
    `Ran a command`.
  - The reason applies FS-03.R108's trimming to the result's first displayable value among
    `content`, `error` and `result`, reading ACP-wrapped text blocks as their text.
  - Labels clip to 80 characters and reasons to 120, single line, with an ellipsis.
  - `ToolCall` drops the **running** suffix when its `ThoughtScope` is not live (a completed
    turn or terminal child), so an unanswered call in history never reads as running.
  - Each transcript view builds one result map with `resultsByCall` over its whole nested list,
    including child activity, and passes it through every `groupTranscriptRows` call. A call
    therefore still reads its outcome when an unanswered permission or another row separates it
    from its result, even when that row splits a completed turn into separate parts.

  **Consumers.** `ToolRun`, desktop `TranscriptView`, phone `AgentScreen`, `ChildActivity`,
  `WorkingIndicator` and R146's `RunningTasks` all call it (INV §2).
  - Each call renders its line with its matching `tool_result` folded in by `tool_call_id`, so a
    result never renders a row.
  - The `ToolCall` argument disclosure and `ToolResult` body are deleted rather than hidden
    (INV §10). Their selectors leave the stylesheets (INV §13).
  - Tool results stop being new annotation targets. An existing tool-result annotation shows on
    its call's line, and its stored target is not rewritten.
  - `PermissionPrompt` keeps its full request.

  **Out of scope.** `markBackgrounded`, `groupTranscriptRows`'s "Ran N tools" grouping and the
  unknown-event JSON fallback are unchanged. There is no Go, API or storage change.

  **Proof.** FS-03.A84's table-driven `toolLine` tests use fixtures copied from retained Claude
  and Codex transcripts, plus component tests on desktop, phone and child surfaces. The
  `tool-call` presentation hook's states are `running`, `background-running`, `background`,
  `completed` and `failed`; the `tool-result` hook and transcript variant are removed.

- **R148 — Annotation source-recording choice shares the existing batch owner.**
  For FS-13.R35–R36, extend `annotationStore` with the per-source batch checkbox value, treating
  missing stored values as checked. Reuse its hydration, source deletion, expiry and cap paths;
  clear the value when the batch ends by discard, last-draft removal or acknowledged send.
  Drafts captured during an in-flight send survive as the next batch with the checked default.
  Adding/editing within a pending batch, switching target, cancelling launch, changing layout,
  source navigation and reload do not reset its choice or already-launched recipient identity.
  Self delivery always uses recording irrespective of the hidden checkbox value.

  Extend `useAnnotationDelivery` and `annotationBatch` once for desktop and phone; serialize the
  inverse as TS-03.R75's `omit_source_record` only when unchecked and assigning to another/new
  agent, including new-agent preflight before its recipient ID exists.
  Keep this value in the submitted snapshot through preflight, launch and delivery; disable edits
  while validation/launch/send is pending. Changing it before a new attempt resets command identity
  under the existing payload-edit rules; an identical retry retains the command ID and choice.
  A failed post-launch send retains that recipient rather than launching again. Continue clearing
  only acknowledged submitted drafts and naming their destination even when `seq=0`.
  Persist the exact launch submission (payload, command and recording choice) with the existing
  per-source tray before delivery, retaining it through response loss and reload until acknowledgement.
  Later captures remain the next batch; they neither expand that retry nor get cleared with it.

  Place the native labelled checkbox beside destination controls in the desktop tray and phone
  sheet, visible for another/new agent, keyboard accessible and reachable with the phone keyboard
  open. Reuse current control styles; no new visual system or modal. Rename the annotation
  destination and associated launch/retry copy to **New agent** on desktop, phone and room trays;
  preserve internal target discriminants and ordinary durable-task terminology. Room trays gain
  no recording option. Verify batch lifecycle and wire payloads through existing store/delivery/
  component tests, and complete FS-13.A25–A26's focused rendered assignment journey (INV §2,
  INV §8, INV §10, INV §11).

- **R149 — Pipeline study presentation extends the existing feature seams.**
  FS-12.R71 is implemented in the pipeline feature components and layered feature CSS,
  reusing shared controls and semantic tokens. The existing query/store and control eligibility
  remain the data authority; ledger refresh feedback derives from the query's actual fetch
  state and does not claim a connected stream. State and final outcome retain separate
  labels. No new theme, dependency, API, storage preference or synthetic execution model
  accompanies the visual overhaul. Browser evidence covers the real routes at 1024px and
  1440px in Core, Sky & Grove and Studio, including long content and loading/error/empty states.
  Stage work cards expose the task record's state to local pipeline CSS through `data-task-state`
  for FS-14.R39. The running dot reuses the existing state pulse and respects reduced motion.

- **R150 — retired 2026-10-30:** unshipped session-hint presentation withdrawn; FS-01.R57
  reuses the existing quota banner and scheduled-continuation presentation.

- **R151 (shipped 2026-10-31) — Boring Night is one locally bundled dark skin.** Add the id
  `boring-night` to the Go validator, `BUILT_IN_SKINS`, the Settings and phone appearance options,
  the visual matrix, and `presentation/contract.json`'s skin list in lockstep; the contract shape
  and version do not change.
  `styles/skins/boring-night.css`, imported by `index.css` and `remote.css`, keeps every rule in
  `ad-skins`, declares its raw palette only as `--ad-boring-night-*` on `:root`, and maps public
  semantic tokens under `:root[data-skin="boring-night"]`, which also sets `color-scheme: dark`.
  Palette from the Make study: canvas `#0d192b`, panel `#1e334e`, raised `#243b56`, emphasis
  `#294760`, ink `#e7edf5`, body text `#d0dce9`, muted `#acbdd0`, borders `#354d68`/`#4b6580`,
  coral action `#e99a87` with ink `#14263e`, blue secondary `#b3d2ea`; states running `#e99a87`,
  waiting `#edc585`, done `#a9d2c3`, error `#f0a8a4`, idle `#acbdd0`, unknown `#a1b3c9`;
  technical `#172b43`/`#223952`/`#cedbec`. The `body::before` ornament is a CSS-gradient ledger
  grid (fine 24px lines plus a stronger 96px tier in `#8aaed2` at low opacity) instead of the
  study's SVG, so no asset is added. `--ad-highlight` stays the dark emphasis fill (user message,
  marked file line, active picker row); because it cannot also be read as a foreground there, the
  public token `--ad-highlight-foreground` (Core default `var(--ad-highlight)`, so other
  appearances are unchanged) carries highlight-as-line/text uses — syntax `function`/`property`
  tokens and the composer file-drop outline — and Boring Night maps it to amber `#edc585`. The
  presentation test resolves each appearance's chain and requires 4.5:1 against the technical
  background. Diff, terminal and Mermaid colors derive from the semantic tokens unchanged. No
  provider, storage, route, or feature-CSS override is introduced (FS-12.R72, TS-02.R62,
  TS-03.R77).

- **R152 — HTML previews use the native browser inside an opaque sandbox.**
  FS-03.R109 extends the shared `FileViewerView`, its existing Rendered/Source preference and
  saved tabs, not the Markdown renderer. Only complete HTML snapshots without a source-line
  citation render in an iframe with `sandbox="allow-scripts"`; omit same-origin, forms, popups,
  downloads and top-navigation permissions. Prepend a host-owned CSP before user markup:
  subresource/connect/frame/base/form sources are denied, inline styles/scripts are allowed,
  and embedded data/blob images/media and data fonts are allowed. CSP restricts the initial
  document's subresources/fetch, not native navigation within the still-sandboxed frame; no
  general browsing or network-isolation guarantee is added. No raw file-serving route is
  added. The frame fills the reader's content area and is recreated on Reload. Source remains
  exact and supports annotations; preview annotation/scroll capture is unavailable. A minimal
  frame context-menu message may only request the existing parent menu: validate the sending
  window and finite in-frame coordinates, and never execute a host action from a frame message.
  Only explicit selection of **Open in browser** dispatches the local POST, with the correct
  session or retained room source. Shared menu helpers retain Copy path and failure toasts.
  Phone callers omit the host-action callback and the remote server never registers the route.

- **R153 — Refresh keeps the existing snapshot mounted.** FS-03.R110 extends
  `useFileReader`, `FileTabsReader` and their injected session/retained-source loaders with a shared
  probe capability; never fall back from a room/phone loader to an unrestricted session route.
  Poll only the selected file in each visible mounted reader, at most once per second with one
  request in flight per tab. Schedule probes/reads through the existing four-outstanding-per-owner
  limiter, retaining one latest pending intent per tab. Do not enqueue interval backlog. Pause on
  document hidden, unmount or source change; cancel queued work and fence in-flight completions
  by owner/source/tab/request generation. Resume with a probe on visibility, selection or reconnect.
  Require an observed fingerprint to remain unchanged for two seconds before fetching; verify
  the returned snapshot still matches that observation. A changed observation or `file_changing`
  restarts the quiet window. Retain only one newest candidate, never a stream of file versions.
  On failure preserve content, expose retry and back off probes to at least five seconds until
  success or explicit retry. Timers and read locks are released by the same lifecycle cleanup.

  Keep refresh state separate from the loaded snapshot; never enter initial-loading presentation
  during refresh. Preserve per-mode anchors/clamp as existing Reload does. Selection within the
  viewer, edit mode and comparison gate application; after selection ends apply only the newest
  settled candidate. Manual Reload cannot discard an edit. The spinner occupies fixed space beside
  existing status/read-time content, with accessible changing/updating text, no content overlay,
  dimming, pointer interception, layout motion or repeated live-region announcements. Use existing
  tokens and a static reduced-motion state. Snapshot read time advances only when applied. Do not
  report an agent's turn finished based on a quiet file. This supersedes R144's prohibition on
  background refresh only for selected-visible-file work; no inactive-tab refresh is introduced.
- **R154 — Editing shares the source-qualified file-tab owner.** FS-03.R111–R112
  uses the existing reader toolbar and feature-owned state, not a separate editor route. Reuse
  the shared multi-line input primitive with a bounded scrolling source-editor configuration;
  no editor framework is required. Edit captures exact source, base revision and draft generation;
  Save submits that generation through the injected session/retained-source save capability.
  Dirty state stays visible in its tab and reader. Restore prior rendering mode only after a
  definite successful save or explicit Cancel. Comparison shows current disk text and the draft,
  retains both on failure and adopts a reviewed revision only on explicit operator action.
  Do not advance the base revision merely because a probe/read completed. Keep editing/source
  selections out of annotation capture; existing saved annotations continue to use their original
  snapshots. Save replies cannot clear newer edits or revive an old source/tab. When the same
  owner/source/path/edit lineage still holds newer text, acknowledge the submitted generation and
  advance that surviving draft's base to the returned saved revision without changing its text;
  persist the transition transactionally and keep editing/unsaved state active. A reply from another
  lineage cannot mutate the current draft, even if its path matches. Unknown save
  outcome requires reread/comparison, never automatic retry. Phone has no save callback or Edit
  affordance; server denial remains authoritative. Validate keyboard focus, read-only reasons,
  selection gating, quiet refresh, comparison and recovery in rendered actual-product journeys.
- **R155 — Recoverable edit drafts are separate bounded browser data.** Use a
  feature-owned versioned IndexedDB store separate from `chuck.file-tabs.v1`; R141's descriptor
  record remains byte-free. Key by browser origin, owner kind/id, retained source identity and
  normalized requested path, retaining the base revision/target identity. Aliases may hold separate
  drafts but cannot bypass server conflict checks. Store exact source draft, base revision and
  prior display mode; never persist rendered DOM, save promises, server authority tokens or image
  bytes. Admit at most 50 drafts and 32 MiB of encoded draft records in this origin; each edited
  text is at most 2 MiB UTF-8. Validate version/schema/count/bytes on restore and bound reads
  before accumulating values. Capacity refuses new work; no silent expiry or eviction. Stop typing
  beyond the per-file limit with a visible explanation while retaining admitted text. Persist
  changed text promptly and flush before controlled navigation; label recovery available only
  after durable transaction acknowledgement. Storage errors retain memory and warn that leaving
  may lose changes; controlled leave requires acknowledgement, and page unload uses the browser's
  native unsaved-work guard while persistence is pending/failed. Successfully saved/submitted
  generations and explicit discarded drafts are removed transactionally; newer generations remain.
  Before replacing or removing a persisted draft, compare its lineage and generation against this
  page's last acknowledged version inside the same read-write transaction. Stale pages cannot
  overwrite or delete another page's newer durable work; refused writes retain memory and leave
  recovery unavailable for that unpersisted text.
  Keep closed-tab drafts discoverable in the owning reader's **Unsaved edits** recovery action,
  including a recovery entry in the owning chat/room when the reader is closed or no tabs are open.
  Restoring one reopens its original source-qualified tab and
  compares its base to disk before Save; no restore triggers an automatic write. Owner deletion
  removes its drafts with an unsaved-work warning, while archive/stop does not. Clearing browser
  site data removes them; there is no server copy or cross-device sync. This is the explicit
  content-persistence exception to R141, without changing saved-tab descriptor compatibility.

- **R156 — Project search belongs to its existing feature owner.**
  FS-05.R46–R55 extend the scoped project heading using the existing field, dialog/keyboard and
  semantic-token seams; feature code owns query/debounce, result paging, routing and errors.
  The page renders one search owner per project, outside the grid's empty/populated branches, so
  the open dialog, focus and last query survive agent-count changes and reset with the project.
  Debounce by 250 ms, abort superseded reads and guard completion by project/query generation.
  Render one compact row per chat with its actual name, lifecycle state and plain-text excerpt;
  preserve the grid, launch controls and long project-name readability at the desktop floor; the
  header's title and FS-02.R89 summary stay within their column and never overlap its controls.
  Support the declared keyboard flow, loading, empty, retry and location-unavailable states;
  clearing/dismissing a search leaves the grid state intact. Load more uses the rendered result
  count; detect duplicate/reordered boundaries and refresh the head using the Archive's existing
  merge/recovery pattern rather than duplicating or omitting chats. No persistent search history,
  second transcript cache, new design system, animation dependency or phone search is added.
  Any new public presentation hooks join the existing contract during implementation.

- **R157 — One shared source-aware reveal serves live and archived chats.**
  A result navigates to `/agent/{id}` or `/archive/{id}` using current archived identity and adds
  `search_doc`, `search_rev`, `search_start`, `search_end` to the URL from TS-03.R83's reference.
  Preserve unrelated route parameters, including saved file-reader tabs. Parse/validate the
  reference on direct load/back/forward and resolve it using the same feature-owned helper on
  both routes. A link carries no excerpt text, local filesystem path or executable instruction.
  Resolve after session identity/transcript hydration; scope every async completion to the current
  agent/reference and cancel on route change. If archival changed since search, open the correct
  existing route without restoring/resuming. Unavailable location retains the readable chat and
  explicit normal-opening alternative, never a misleading success highlight.

  Extend `TranscriptView`'s existing reveal and the shared live/replay `appendRenderedEvent` fold,
  rather than adding a second transcript renderer. Retain constituent source seq/part offsets when
  adjacent assistant deltas merge, separated by activity identity; translate UTF-8 source bytes to
  JavaScript UTF-16 offsets before addressing rendered text. Map a source range to its containing
  bubble and the actual passage within it, not merely its first event. Use the Markdown renderer's
  existing source positions (and code-block source ranges) plus literal text/attachment/annotation
  ranges; preserve sanitization and link handling, never inject engine-generated HTML. A range that
  is not directly rendered reveals its containing source block with a plain-text matched-excerpt
  indication, without claiming an inline word highlight. Expand the containing turn and any
  existing disclosure needed to see that source, scroll/focus once after rendering, and visibly
  mark the target using existing semantic highlight/focus tokens. Clear the prior target on a new
  reference or agent; rerenders do not repeat the reveal or reopen a turn the reader then closes.

  Set the transcript into explicit reading mode before the initial bottom-follow effect or resize
  observer can move it. Live append, reasoning, image/diagram layout and late hydration must not
  pull it away; the existing Jump to latest action explicitly restores following. Preserve normal
  open-at-latest behavior without a search reference. FS-05.A29–A32 require rendered live/stopped/
  archived journeys, direct-link reload and keyboard focus at 1024 px and a wider desktop in the
  supported appearances, covering collapsed turns, long messages/Markdown/code, later merged
  deltas, attachment names, multi-event excerpts, unavailable sources and new replies during
  reveal. Automated source tests alone do not close these rendered gates (INV §1/§2/§8/§11/§17).

### 2.19 Desktop composer editing

- **R158 — One bounded edit history for the desktop composer.** FS-03.R113–R116 use
  the existing `Composer` and native `AutoGrowTextarea` on the full agent page and expanded
  dashboard pane. Keep the behavior in the chat feature. One local history orders native text
  input and explicit replacements, with before/after text changes and UTF-16 selection endpoints
  and direction. Observe native input and its pre-edit selection. Let the browser perform
  ordinary deletion, typing, paste, cut and input-method composition. Record composition once
  it commits. Never route a composing key to list formatting, autocomplete acceptance or Send.
  Group only adjacent, same-direction collapsed deletions within 500 ms of the last edit or
  during the same uninterrupted key hold. Caret or selection changes, blur, another kind of edit
  and undo/redo close the group. Undo or redo advances the same history once per invocation.
  Handle the platform shortcuts and browser history input events when delivered to the textarea.
  Do not record a native history replay as a new edit. A new edit clears redo. Retain up to
  100 undo/redo steps and 4 MiB of recorded text per mounted composer, evicting the oldest undo
  steps. An edit too large to record leaves its text intact and starts a fresh history. History
  stays in memory and is never persisted, transmitted, or logged (INV §1/§2/§3/§16).

- **R159 — Edits share the current draft's write path.** User edits, list commands,
  picker replacements and replay commit text once through `setChatDraft`, advancing the current
  draft revision and synchronizing the picker from the resulting selection after React commits
  the value. Capture the actual selection before the shared picker accept path mutates text,
  including pointer acceptance, and replay the stored replacement without consulting fresh
  suggestions. Retain the existing picker request fencing and Think Tank caller behavior.
  Scope history and pending selection writes to the mounted composer, agent and draft lineage.
  Treat hydration, held/withdrawn restoration and other external replacements as new history
  baselines. Clearing submitted text ends its lineage without recording a deletion.
  A definite refusal or uncertain-send restoration uses the existing draft recovery path and
  may establish a fresh baseline only for the still-owned revision. Later replies cannot reset
  a newer draft's history or selection. Keep attachment ownership and delivery handling in the
  existing send/steer paths. Undo/redo affects text only. The persisted draft shape and prompt
  contract stay the same (INV §1/§2/§3/§10).

- **R160 — List commands edit only the current numbered item.** Resolve the
  logical line, enclosing list and active code fence from draft text when a list shortcut is
  invoked. Recognize decimal period markers in ordinary list context. Use the parent marker's
  content column for nesting and the nearest preceding item at the destination level for its
  next number. Start a new child list at one. Generate CommonMark-compatible prefixes.
  Change only the current line prefix or insert the new line and prefix, leaving the rest of
  the draft exact. Store a continuation's newline and generated marker as separate undo steps
  while committing the visible result once. Preserve the body-relative caret on indentation and
  promotion. For an ambiguous list context, invalid destination, selection or code fence,
  use the ordinary newline or focus behavior. The picker gets first refusal on its shortcuts.
  With the picker closed, Escape in a list arms a one-shot focus-navigation bypass for the
  next Tab/Shift+Tab. Clear it on other interaction or blur. Use FS-03.A89–A91 to verify real
  keyboard and pointer events, selection, exact payload, and draft isolation in both desktop
  entry points. Exercise a held key, an input-method composition sequence, a delayed send with
  newer edits and platform undo/redo. Component tests alone do not close the rendered keyboard
  gate (INV §1/§2/§10/§17).

- **R161 — Mail detail expands in place.** This presents FS-06.R45 over
  TS-04.R108's `notice.mail` detail. Durable events, R147's labels and annotation targets stay the
  same.
  - **Received:** `NoticeRow` renders an `origin:"chuck_mail"` notice with
    `mail.direction:"received"` as its existing collapsed summary, plus one disclosure.
  - **Sent and read:** `groupTranscriptRows` joins a mail notice with `direction` `sent` or
    `read` into the current tool run, as it does for answered permission chips. A record has no
    call id, so it attaches only to a call proven by the run's order: an unattached call of the
    matching `send_message` or `check_messages` tool that has no result before the record and
    starts before the first result of any such call. The owner must start before the record, even
    when a thought joins an earlier standalone record and a later call into one run. A call
    answered earlier, such as a denied one, or started later cannot own it. With no such call, or more than one (parallel calls),
    the record stays its own line; records never pair first-in-first-out.
  - **Turn completion:** sent and read records are turn activity, so a completed turn tucks them
    behind its activity control with their calls. Received mail stays in the reading path.
  - **Tool matching:** a call matches by tool name. That name is the suffix of a
    `mcp__<server>__<tool>` or `mcp.<server>.<tool>` title or name, or Codex's `args.tool` with
    an `args.server`, for a messaging server.
  - **Expandable line:** the matched `ToolCall` line keeps its R147 label and gains the
    disclosure. An unmatched record renders as its own collapsed mail line in the run. Outside a
    run, it renders as a one-line run.
  - **Expanded content:** one shared `MailDetail` component renders each message's
    sender/recipient, subject, waking/deferred, time, any error, and the body. The body goes
    through the existing assistant Markdown renderer. A truncated record says so.
  - **Phone:** `AgentScreen` reuses the same components, so the phone matches desktop.
  - **Think Tank:** room activity never carries mail detail. TS-14.R10 keeps private mail out of
    room storage, REST and SSE, so a room's mail call stays a compact receipt. The participant's
    own transcript still expands its mail.
  - **Not changed:** the working indicator and `RunningTasks` ignore mail notices. Every other
    tool line keeps R147's one-line limit.

  Verify with FS-06.A33: grouping and matching tests that include parallel same-tool calls and
  unmatched records, component tests for each direction, and the phone check (INV §2/§10).

- **R162 (implemented 2026-11-12) — Message fork actions and the quota view reuse existing controls.** For
  FS-01.R58, desktop chat adds **Edit** to the person's message actions and **Fork from here** to
  the last reply of a completed turn, enabled only from TS-03.R86's server-computed
  `fork.available`; a disabled action shows the server's reason as its accessible description.
  Both open the existing confirmation dialog primitive with the fixed file caveat, call the clone
  route once, then follow Clone's navigation; `compose_text` seeds the new agent's composer draft
  through the existing draft store and is never auto-sent. `AgentScreen` (phone) and terminal
  views render neither action. For FS-09.R83, the Subscription quota disclosure renders
  TS-03.R85's projection as delivered, on desktop and phone alike, with no Refresh control and
  no request on open. No new
  primitive, token, motion or preference is added. Verify with FS-01.A40 and FS-09.A52:
  component tests for each enabled/disabled reason and the confirm/cancel paths, and the rendered
  desktop journey in all supported appearances (INV §10).
  *As built 2026-11-12:* both actions are items in the transcript's existing right-click message
  menu beside Copy and Annotate (`forkActionFor`, `ForkConfirmDialog`), on the agent page and the
  dashboard chat pane; `PointerContextMenu` items gained `disabled` and an accessible description.
  The quota disclosure is a native `<details>` with a `<meter>` per known window, rendered in
  the presentation fixture; the rendered fork-action journey is still owed. Planned R171
  replaces this item's message-action presentation and clone-based Edit.
- **R163 — Local prompt echo reconciles by request id.** For FS-03.R118 the transcript
  store pairs an unsequenced local `user_text` with its sequenced event by comparing the echo's
  `message_id` to the event's `request_id`, in both arrival orders and in the reconciliation tail.
  The composer's already-delivered check and the held-message clear use the same id. Text equality
  remains only for a sequenced event without `request_id`, bounded as today by the enclosing turn
  and, for a held message, by its accepted sequence. No new wire field or stored data is added.
  *Why:* text matching is ambiguous for repeated prompts and was correct for one arrival order
  only (INV §19). *Verify:* store tests for both arrival orders, repeated identical text and the
  no-id fallback, with fixtures built by the real client serializer (INV §17).
- **R164 — Desktop and phone share one input-delivery implementation.** Send, Steer,
  retry of an uncertain or failed send, attachment-send completion, withdraw and the recovery
  offer are implemented once, in shared hooks and one recovery-offer component under
  `ui/src/components/chat`, and used by both the desktop composer and transcript and the phone
  agent screen. Each client supplies only its own projection of agent and held state (the desktop
  stores, the phone connection) and its own layout. The phone continues to show a sent prompt only
  from its sequenced event; it gains no local echo. Neither client's behavior changes. *Why:* the
  phone re-implemented these paths and each copy has needed its own fixes (INV §2). *Verify:* the
  existing desktop and phone input tests pass against the shared hooks; one shared test suite
  covers accepted, held, queued, uncertain and refused outcomes for both projections; the phone
  render harness checks the composer and recovery offer at phone width (INV §13).

- **R165** `(implemented 2026-11-24)` — The existing desktop onboarding gate uses TS-03.R87's first-chat
  flag for fresh homes and retains the existing path for other homes. Keep one mounted setup
  form with independent provider checks and a stable, operator-changeable ready selection.
  Reuse the existing project picker, folder control and launch services. Keep the selected
  folder, backend and confirmed create/launch results in the mounted form during repair.
  A later response cannot change the selection or write status for a newer check.
  On completion, navigate to the confirmed chat. If only the completion write fails, keep
  the setup form mounted with the chat link and a completion retry that never relaunches.
  On the Antigravity path, keep the selected model and repair actions beside the provider
  selector. Keep the Claude and Codex checks reachable through a disclosure.

- **R166** `(implemented 2026-11-24)` — Settings displays FS-09.R84's provider action with target-scoped
  dirty tracking. Refresh reads a saved target even when other drafts are dirty. Save & check
  submits that target only with its catalog validator and captures its submitted draft revision.
  Merge the committed target and added model entries into the saved baseline. Preserve later
  edits, including removed draft models, and unrelated drafts. Keep the editor's existing
  stale-document protection when a new
  ETag cannot be adopted without reconciliation. The catalog-wide editor remains the path for
  create/delete, retype and coordinated default changes. FS-04.R65 reuses the existing Add
  backend dialog and create API with one submit and an explicit native-link option.

- **R167** `(implemented 2026-11-24)` — Use one desktop link builder for FS-09.R85. Derive the backend id
  from the checked or submitted target and the existing typed provider status/error, never
  from error prose. Link to `/settings?tab=backends&backend=<id>` in a new tab with an accessible
  name that indicates this. Use `rel="noopener"`. Select Backends from the validated query and
  focus the matching card after load. Open its Advanced disclosure when it contains the provider
  repair controls. An invalid or removed target leaves a usable Backends list with an explanation.
  On return to the originating mounted form, refresh only the affected backend's readiness or
  next-start metadata and reject stale results by selection. Make no launch request on return.
  Keep the phone's local-settings boundary. Verify FS-04.A42 and FS-09.A54 in the rendered
  desktop flow with keyboard activation, focus, return, and preserved edits (INV §8/§10/§13/§14).
- **R168** — A reconnect refreshes every server-backed view without a list. When the
  desktop event stream opens or reopens, the client invalidates all server-backed queries through
  one call, and open transcripts keep their existing sequence-based refetch. No feature registers
  itself in a reconnect list. The phone's hydration revision already covers its own reads and is
  unchanged. Rendered output is unchanged. *Why:* the per-family list omitted open run details,
  then schedules and configuration sources, so a view stayed stale after a dropped event until a
  remount (INV §1, §16). *Verify:* a reconnect test that invalidation is unfiltered, and that a
  query family added without touching the stream client is refreshed.

- **R169 (shipped 2026-11-15) — Pipeline forms preserve the existing template and launch contracts.** For
  FS-14.R110–R111, edit the complete v2 template draft through the existing template client.
  Generate filename-safe keys for new manual templates and unique keys within the draft for new
  stages, output values and Think Tank participants. Assign each key once per draft item. Preserve
  saved, imported and proposal keys through renames and unrelated edits. Use the existing create
  endpoint for new manual drafts and the update endpoint for edits to existing templates. Determine
  that intent from how the editor was entered, including the existing proposal workflow. A create
  conflict preserves the draft and cannot turn the next save into an update of the conflicting
  template. Regenerate a generated template key only after a definite create conflict. An uncertain
  save retains the same key and reconciles through the template read against the submitted draft
  before a retry.
  Select handoff sources by their existing key and serialize the current binding fields, preserving
  explicit aliases and flags. Reuse canonical save validation and preserve the whole draft on a
  refusal or when closing optional controls. An exact proposal uses its unchanged payload and
  existing confirmation and edit invalidation.
- **R170 (shipped 2026-11-15) — Pipeline views project labels and errors from the existing records.** For
  FS-14.R110/R113, use existing name resolution and the run's frozen template for historical stage
  labels. Distinguish equal labels with context such as their stage or participant position. Use
  TS-09.R73's pipeline Think Tank member labels for newly launched rooms.
  Use field paths and diagnostic codes to identify the corresponding visible control, expand it if
  needed, and present a named problem or a human-readable fallback. Raw identifiers remain in
  routing, payloads and deliberately opened exact proposal details. The desktop form uses the
  existing configured runtime resolver and groups Setup rows only when the resolved backend,
  model, effort and fast mode match. Keep slot-level choices in Review. Optional run naming uses
  the existing template-title fallback and preserves a supplied name. The phone uses its existing
  launch and workspace controls. Use the existing request and mutation clients. *Verify:*
  FS-14.A72/A74 through serialized requests and rendered authoring, validation, and launch journeys
  on the affected desktop and phone surfaces (INV §2/§3/§5/§8/§11/§13/§17/§20).

- **R171 (implemented 2026-11-20) — Desktop message icons share actions with the existing context menu.**
  For FS-01.R60–R62, TranscriptView's root user/assistant text-message composition renders Copy
  and Fork icons, plus Edit only on the latest sent message, using TS-03.R91's affordances.
  The same action descriptors drive its hover row and existing right-click menu. Reuse the
  current semantic tokens and compact icon primitive styling, with transparent resting fill,
  muted stroke, no border and accessible target sizes. Reveal at the top right on message
  hover or focus-within, retain visibility while crossing to controls, and show quiet hover
  feedback and a clear keyboard focus indicator. Accessible names, tooltips and disabled
  reasons remain legible in every supported appearance. Reserve enough room to avoid
  covering the first line, code selection or attachment controls. Use no new preference,
  icon library or animation dependency; honor reduced motion for any existing transition.

  Edit opens a feature-owned inline textarea seeded from the selected message, retaining
  attachments and the ordinary composer draft. Use existing textarea, button, validation and
  input-recovery primitives for Save and regenerate, Cancel, progress and failures.
  Keep the same request id after accepted submission or a lost response, query its receipt
  before allowing another save, and consume the committed history revision before showing the
  replacement turn. A stale selection preserves the local edit and offers reloading current
  history. Fork keeps its existing confirmation and navigation. Copy uses the shared
  clipboard helper with success feedback and the existing visible failure path. Phone and
  terminal gain no action row but must consume revised history through TS-03.R91.
  Verify FS-01.A42–A44 on the agent page and dashboard pane at the supported desktop floor,
  with long content, all appearances, keyboard focus and reduced motion (INV §1/§2/§8/§10/§13).

- **R172 — One project modal owns browse and preview.** For FS-11.R11–R16 use the scoped
  project header and existing dialog, search, menu, and file-viewer primitives. Fetch one TS-03.R93
  catalog on open or Refresh and derive folders, query and file type filters from metadata. If the
  catalog is incomplete, opening a known folder requests its own bounded catalog. Keep both
  table navigation and preview in one dialog, with distinct Back to files and Close actions.
  Keep list context in that dialog only. Fence responses by project, scope and request so a closed
  dialog or changed project cannot display old data. A wide table scrolls inside the dialog, and
  its headers and the search controls remain available while scanning. Reuse appearance tokens
  with no motion beyond R200's folder change. Verify the real project route at the supported desktop floor and across
  appearances, including empty states, long paths, focus, keyboard operation and reduced motion.

- **R173 — Shared actions and source-qualified preview.** Use the existing file viewer
  with an explicit project loader and no editing or annotation callbacks. Resolve relative file
  links from the previewed file in the same project loader. Reuse shared file-action composition
  for the project table and chat menus, including clipboard/failure feedback. Bind Finder to the
  originating scope and local host capability in TS-03.R94. The project HTML command opens a
  first-party viewer page synchronously from the operator action with no opener, using an encoded
  relative file reference in the URL fragment. Its preview fills the available viewport beneath
  the shell and reader toolbar. It uses the same scoped JSON loader and opaque
  sandbox and CSP in R152. Never serve original HTML as the top-level document or redirect the
  project action to the native browser launch route. Keep the source list context in its original
  tab. Verify independent tabs, refusal of out-of-root links and preservation of the existing chat
  HTML and annotation actions.

- **R174 — Share a bounded CSV table renderer.** For FS-03.R120 derive CSV rows once per
  complete text snapshot in the shared file viewer. Recognize case-insensitive `.csv`, support an
  initial UTF-8 BOM, CRLF/LF records, escaped quotes, quoted newlines and empty fields, and keep the
  exact source independently of the parsed rows. Use literal cell text and numbered columns, with
  the first record initially present as data. When the user declares a header row, use it as
  the header labels and exclude it from type inference and sorting. Bound table parsing and rendering to 1,000 rows, 100
  columns and 20,000 cells per snapshot, and fall back to labelled Source if any limit would be
  exceeded. Do the same for invalid quoting, differing record widths or a truncated snapshot.
  A cited line stays in Source. Preserve the existing source actions, safe inline rendering,
  freshness behavior and reader-specific authority. Use a semantic table with local horizontal
  scrolling, and render its cell values without HTML interpretation or formula evaluation.
  Use header buttons and expose `aria-sort` on the active column. Keep the sort key and direction
  in the active file view. A numeric column has at least one nonblank value and every nonblank
  value parses as a finite decimal number. Compare other columns as text using the UI locale.
  Compute a sorted row projection with original indices as the tie-breaker and blanks last in
  either direction. Preserve the snapshot and Source order. Reapply the active sort on refresh
  while the column exists and start a different file in file order.

- **R175 — Resolve sent annotation anchors in the current conversation.**
  The desktop and phone card use the retained event sequence, including folded source
  sequences, against the loaded transcript. Reuse turn and activity disclosure state
  and scope navigation to the mounted transcript. Resolve quotes from rendered text
  inside the source row. Navigation needs no transcript writes or new wire fields.

- **R176 — Share command completion with the phone composer.** For FS-20.R57–R58,
  reuse the chat autocomplete command matching and invocation formatting. Scope the phone
  caller to the command source and its four prefixes. Filter the bounded TS-03.R24 snapshot in
  memory as the query changes, with at most one active lookup per open token. Key the lookup and
  its selection to the mounted composer, agent, live runtime identity from the existing agent
  snapshot and active token. Invalidate results and pending
  selection on dismissal, loss of the token, external draft replacement, agent/runtime change,
  offline transition or unmount. A late response cannot reopen the popup or replace draft text.
  Render the advertised strings as text. Pending, empty and refused reads are local picker states
  and leave phone input delivery available under its normal rules (INV §1/§2/§8/§16/§23).

- **R177 — Accept in place through the phone draft path.** Use the textarea's current
  selection to verify the token before accepting. Defer detection and acceptance during IME
  composition. Composition belongs to one textarea; replacing or unmounting it, such as on a
  pane switch or Stop/Resume, ends the deferral. Apply one text replacement through the same browser-local draft path as typing,
  then restore textarea focus and the caret after the inserted text. Only the existing Send and
  Steer controls submit. Use the shared picker presentation with a phone anchor and a scrollable
  list sized to the visible viewport with the software keyboard open. Verify the geometry and
  touch-to-typing sequence in FS-20.A29, and stale response and failure behavior in FS-20.A30
  (INV §2/§13/§17).

- **R178 — Compose the Tasks list as a single column of related work.** Implement
  FS-16.R62 in `TasksPage.tsx` and `tasks.css`. Use the existing group list as the card
  surface, with a quiet border, shared radius, and separators between task entries. Bound the
  reading column to about 930px of content and let it shrink with available width. Align
  status badges and detail chevrons on the trailing side. Wrap long names and wait reasons
  before reducing type size; retain bounded indentation and explicit relationship language.
  Use task state and attention from `taskWork.ts` with semantic surfaces, text and status tokens
  in every built-in appearance. Reserve the stronger surface treatment for attention, and
  keep state legible in text. Schedules and completed history retain their existing disclosure
  and ordering roles.

  Reuse the existing task and schedule queries, `projectWork`, `rowVisibility` and the existing
  task identities, draft ownership and session collapse store. Compose the summary from the
  existing status, reason and relationship data. Preview long condition lists with a count of
  additional conditions. Avoid repeating a relationship already expressed by the wait reason.
  Render full incoming and outgoing relationships in detail and retain
  the visible cross-branch Reveal control where R92 applies. Keep detail and descendant
  controls independent, with anchor links and Reveal as sibling controls. Preserve stage
  ownership checks, recovery affordances, stale/error rendering, and focus and inspection pins.
  Render the Tasks route against the state and appearance matrix in FS-16.A45
  (INV §1/§2/§8/§13).

- **R179 — Capture the phone bottom-refresh gesture and present its progress.**
  `usePullUpRefresh` owns FS-20.R60's gesture with a non-passive touch-move listener.
  Capture the first upward vertical movement from the newest message, prevent native scrolling
  through every subsequent reversal, and release ownership on end, cancellation, additional
  fingers or teardown. Keep capture separate from visible progress so returning below the hint
  threshold cannot resume scrolling mid-gesture. Leave downward and horizontal starts to native
  scrolling and retain FS-20.R59's target/focus exclusions and newest-message check at release.
  Size the threshold at 40% of the viewport height when the touch starts. A focused text field
  blocks the gesture only within `TYPING_PAUSE_MS` of its last `input` event; focus inside a sheet
  or dialog always blocks it.
  `AgentScreen` renders the `phone-pull-refresh` public hook with `pulling`, `armed` and
  `refreshing` states. SVG rotation reflects current displacement, and the badge translates
  from below the viewport to a viewport-relative stop using eased, bounded pull progress.
  Reduced motion uses the resting position. Commit the refreshing indicator
  before initiating reload. Use semantic surface, radius,
  shadow and state tokens, accessible status and a reduced-motion override for continuous spin.

- **R180 — Present an accepted command name without changing its invocation.** Use
  TS-03.R95 in the desktop and phone agent composers and enable blue names when `inline_names`
  is true. Their command rows use the readable label from FS-03.R122, derived from the advertised
  name in the client; filtering still matches the advertised name and description. In the shared
  accept path capture the advertised name and exact FS-03.R33 invocation
  before replacing the active token. Keep one draft
  text owner with the canonical invocation as its saved text. Track intact picks as composer-local
  ranges and derive the visible text and selection mapping from those ranges. Retain native
  textarea input and focus. Render the visible string with blue spans in a synchronized display
  layer that matches textarea wrapping and scroll, is hidden from assistive technology, and has
  no pointer target. Keep the textarea as the only editable and accessible text surface. Use a
  semantic blue foreground with readable contrast in the supported appearances.

  Shift ranges on edits outside a pick. An edit intersecting a picked name drops the touched
  range and retains the new visible text as ordinary draft text. For copy or cut, expand complete
  picks to the canonical invocation and leave partial picks as visible text. Capture ranges with
  the text and caret in existing desktop undo/redo history and apply a picker accept as one edit. Clear
  ranges on external draft replacement, completed submission or unmount. Read previously saved
  drafts as plain text and keep the existing text and attachment storage and prompt shapes.
  Exercise word wrap, selection, scrolling, composition, undo and redo, plain-text restoration,
  and delivery in FS-03.A96's desktop and phone journeys (INV §1/§2/§13/§17).

- **R181 — Keep phone launch runtime changes in the form.** For FS-20.R61–R62,
  the shared phone `NewAgentForm` owns one runtime draft and reads the existing TS-13.R23
  runtime-options query. Resolve the displayed defaults from that catalog and use the same
  selection for dependent resets and explicit overrides. Preserve the existing server default
  resolution for untouched fields. When the operator adjusts effort or Fast mode, bind the
  override to the displayed backend and model. An absent effort override uses the launch
  resolver's default. A backend or model change resets the dependent values in one form update.
  Resolve the draft against every catalog refetch. Never substitute a default for an explicit
  field the catalog no longer offers. Instead, show the field's stored id as unavailable, cycle
  it to an offered value, keep a Fast mode toggle visible until it is turned off, and disable
  submit while any field is unavailable.
  Keep edits local until the existing `launchAgent` submission, and preserve the draft on refusal.
  Use the existing remote launch route, field allowlist and validation under TS-13.R21/R24.

  Place the control group above Advanced in both launch contexts. Title each control with its
  field name above the value, outside the button, and center the control under its title. Draw
  each cycle button as a borderless pill tinted with the accent state token, with accent text and
  a trailing cycle icon. Use non-submit buttons for cycling and the desktop chat's Fast mode
  switch, a labelled native checkbox drawn as a sliding toggle. Each cycle button exposes the field,
  current value and next value to assistive technology, and retains focus across activation.
  Render a single value as readable text, and omit options the model does not support. Wrap the
  controls and long labels within the sheet, keep the existing touch target and focus treatment,
  and remove duplicate runtime values from the summary. Verify FS-20.A33 in the actual phone
  UI at supported widths and across the supported phone appearances (INV §13).

- **R182 (implemented 2026-12-01) — Present shared-file picks and mentions by name.** For FS-03.R123, the shared
  `@` picker publishes TS-03.R96's `shared_files` under **Shared files**, between file and command
  results, with `rel` as the row label and `@<path> ` as the invocation. For paths containing
  whitespace, use `@"<path>" ` with JSON string escaping inside the quotes. Each source keeps
  publishing independently. In desktop agent composers, accepting a shared row records an R180
  pick named by the path's last segment, with that invocation. Mark the pick as a file name so it
  is never passed through command name formatting. Retain R180's range ownership, editing, copy,
  undo, draft storage and delivery, and its pick colour. Room composers insert the invocation as
  text.

  For FS-03.R131, the desktop `user_text` renderer takes the agent's project `resource_dir` from
  the loaded project configuration. Do not add a session field. Find each `@` at a word boundary
  followed by a path token (an unquoted run up to whitespace or a double-quoted JSON string).
  Decode a quoted token and check that the path starts with that directory plus `/`. Render the mention
  as a native button showing its last segment. Use the pick colour, a tooltip with the
  root-relative path, and an accessible name naming the file and the viewer. Activation calls the
  transcript's existing file-open handler with the absolute path. Missing configuration, a
  deleted project, or a mention outside the root leaves plain text.
  Search highlights and annotation selection keep addressing the recorded text: a highlight that
  intersects a mention marks the whole button, and a copy or selection that covers a mention
  yields its recorded text. Exercise FS-03.A97 in Composer and transcript component tests and a
  rendered desktop check (INV §1/§2/§13/§17).

- **R183 (implemented 2026-12-02) — One question card on desktop and phone.** For FS-03.R124–R129 and
  FS-20.R63, a single `QuestionCard` renders TS-03.R97's `question_request` in `TranscriptView`
  and in the phone `AgentScreen`. It appears at its `tool_call_id` when the transcript has that
  tool call. Otherwise, including Codex's `itemId`, it appears at the tail. Layout differs only
  through CSS. Pending cards stay outside collapsed activity, as permissions do.
  - *Fields.* Each field is a labelled `fieldset`:
    - single choice uses radios and multiple choice uses checkboxes, with option descriptions;
    - text uses a text input, or an `email`, `url`, `date` or `datetime-local` input for
      formats;
    - numbers use numeric inputs;
    - yes/no uses Yes and No radios, plus No answer when optional. Without a default it starts
      unanswered and is omitted unless chosen;
    - a `date-time` default is shown in the `datetime-local` input as the same instant in local
      time and submitted as that instant;
    - a secret text field uses `type=password` with `autocomplete=off`.
  - *Unsaved input.* Input lives in memory keyed by question id. It is never written to drafts
    or storage, and it is discarded on resolution.
  - *Actions.* Client validation mirrors the server, and Submit is disabled until the form is
    valid. Cmd/Ctrl+Enter submits. Skip is always available.
  - *Errors.* A pending request disables repeat actions. A `422` marks the named field. A `409`
    refetches and shows the resolved outcome while keeping the reader's place. Other failures
    keep the input and show the error (INV §8/§19).
  - *Asynchronous actions (TS-04.R147).* Preserve draft fields when the active action becomes
    a follow-up. Render the confirmed mode from the live projection and require a new activation.
    Show the pending count and navigation even when a card is outside the transcript window.
    A question notification focuses its exact card or reads the exact outcome via TS-03.R97.
  - *Time remaining.* The countdown derives from `expires_at`, and the server deadline is
    authoritative. An `aria-live` announcement is made once at one minute left.
  - *Resolved cards.* They show the outcome label and read-only values, and **Hidden** for
    secrets. Long field titles and unbroken values wrap within their columns, leaving room
    for the answer at phone and narrow desktop pane widths. Verify with
    `ui/scripts/resolved-question-render.mjs`.
  - *Notifications.* Toasts and notifications use the **has a question** wording.
  - Verify with component tests, a rendered desktop check at 1024 px and phone checks at
    360/390 px in all appearances with the keyboard open, plus reduced motion
    (INV §1/§8/§13/§19).

- **R184 — Share consecutive thought/tool grouping.** Extend `groupTranscriptRows` and its
  `ToolRun` disclosure for FS-03.R136 on desktop, dashboard and phone. Reasoning rows participate
  in the same run as tools. An isolated thought uses the same disclosure with standalone styling,
  so focus stays on its trigger as adjacent spans or tools join. Use the first row's stable key
  and key detail rows by sequence or, for sequenceless thoughts, by their message ID. Count only
  tool calls and keep the transcript-wide result map and resolved-permission/mail joining rules.
  A live run containing thoughts uses its turn, activity scope and preceding transcript boundary
  for its bounded collapse choice. That choice survives later spans and eviction within the run.
  A generation reset clears live choices. Completed-run choices remain local to their mounted
  disclosure. Grouping does not merge stored spans, cross turn/child
  boundaries or alter ephemeral reasoning admission and retention. This supersedes R102's
  per-span choice only for adjacent spans inside that run and reuses R39's presentation hooks.

- **R185 — Filter child execution detail in the shared presentation projection.** For
  FS-03.R137, `nestActivities` omits child-scoped reasoning, tool-call and tool-result rows
  before grouping, including rows whose announcement has not arrived. Desktop, dashboard,
  archive and phone reuse that projection. Preserve source events and activity identities,
  child lifecycle/nesting/responses, approval/question cards and explicit file-diff reveals.
  Normal file-change visibility still follows the existing Files/Diff rules.
  `currentToolLabel` also excludes child events so the desktop/phone Working indicator cannot
  expose their tool names or treat child completion as root completion. Chat locators share
  `isHiddenChildDetail`: a running child command keeps owner, status and Stop without a
  locator, and a saved annotation quoting hidden child detail keeps its quote without
  **Jump to source**. A room attempt's inspection surface opts out with `childDetail`
  (FS-21.R39), keeping child tool rows and early child thoughts nested. No root-row,
  transcript-store, runtime, retention or provider-contract change is introduced. This
  supersedes R59/R101's child tool-detail presentation and R102/R104's child thinking display.

- **R186 (planned) — Desktop and phone share the chat queue projection and row actions.**
  Extend the R56 tail and R164 delivery seam with the TS-03.R99 ordered snapshot. A mutation
  reply, stream invalidation, reconnect or transcript match refreshes shared state by conversation
  and exact request identity. Fence reads started before a newer accepted mutation. The canonical
  transcript echo retires only its own queue row. The echo counts only when it is visible.
  A pending-write user event neither renders nor retires the row. The row shows as sending until
  the receipt's `writing` commit makes the event visible, and an unsent release returns it to
  recovery (TS-01.R54). On an idle quota-blocked generation, the head row offers **Send now**
  through the TS-03.R99 head admission. When busy, it keeps the existing capability-gated empty
  Steer. Keep assignment entries and recovery actions in their existing semantic sections. Older
  recovery pages belong to the first-page snapshot that supplied their cursor. An accepted
  refresh discards those pages and resumes paging from its own cursor, even if its first-page
  contents match. A late page from the superseded snapshot cannot republish its offers.
  Show the one-row state directly and use the existing disclosure control for two or more rows
  (FS-03.R133). Keep its count and expansion state available to assistive technology. When a
  focused control disappears on withdrawal or delivery, focus the next remaining row action,
  the disclosure, or the composer as appropriate.

  The inline queue editor owns its own text and files, bound to one entry and revision. Reuse
  the attachment controls and browser draft retention mechanics. Keep the original entry
  revision and edit request ID with the text and files across navigation and reload.
  Collapse, a snapshot refresh or a stale
  mutation must preserve the unsaved edit. If a conflict removes the edited row, keep the edit
  accessible with its outcome until the person can reuse or discard it. A failed Save never
  clears the main composer. A full-queue refusal stays in the Send flow with the original draft
  and files intact. Verify keyboard and touch across desktop and phone, including stale Save,
  collapse while rows change, and attachment-bearing withdrawal.

  Plain-text withdrawal on desktop or phone uses the TS-03.R99 draft handoff. The per-agent
  draft record holds a record identity and revision, exact-token handoff slots, an applied log
  of remaining original transfer ranges with their merge revisions, draft text with origin
  ranges, and write-ahead Send snapshots. Edit operations keep origin offsets for surviving
  characters and mark inserted or replaced characters as ordinary text.

  Use the existing browser draft IndexedDB infrastructure for this record, with one
  read-write transaction for every mutation. Import the existing text draft on first use,
  then have all participating composers use this record. Once the import commits, the
  record's identity also fences writers from the old store. Preserve the browser profile
  scope and draft retention in FS-03.R36. An accepted ordinary Send or Steer clears editable
  text in a write transaction only while its identity, revision and text still match the
  submitted draft. The browser retry receipt keeps that identity and revision for exact
  replay and recovery settlement. A missing mark or failed cleanup write leaves the shared
  draft intact. A Send from a tab with no unsaved edit whose baseline has changed shows the
  durable draft and asks the person to review it. Retention eviction clears the record's
  editable text from whichever tab evicts it, and deleting a conversation removes its record
  through the browser-side deletion event. Clearing or evicting editable text must keep
  unresolved Send snapshots, unapplied slots and any token replay evidence still within
  retention. A read failure is distinct from a confirmed
  missing record. When the store cannot be read or written, keep unsaved edits live, report the
  failure and defer any handoff or Send that requires durable transfer ownership.

  On the withdrawal reply, store an unapplied slot under its token before acknowledging.
  A logged token, or a reply past its lease deadline, cannot create a new slot. If slot
  persistence fails, release the handoff to server recovery. An existing slot can retry its
  exact acknowledgement after reload. On successful acknowledgement, apply the slot and log
  its token in the same transaction that removes it. A failed apply leaves the slot available
  to retry. On `handoff_expired`, remove only its unapplied slot and show recovery.

  Before dispatching a Send containing transfer ranges, reconcile the draft and prepare
  its exact outbound payload and request ID using the shared desktop and phone Send encoder.
  Check the UTF-8 byte length of the final serialized JSON, including the request ID,
  tracking marker, escaping and file declarations. For a multipart Send check the exact
  `message` part against the 64 KiB limit (TS-03.R63). For JSON-only Send check the full JSON
  body against the 1 MiB limit (TS-03.R99). Enforce deterministic file count and raw byte
  limits from the selected files. Actual multipart framing and content validation remain
  server checks. Dispatch uses the checked metadata unchanged. On a local limit failure,
  report what needs shortening or removing, keep the draft and files editable, and skip
  the reservation and POST. Revalidate the draft revision and range eligibility before
  committing; rebuild and check the payload again if they changed.

  Commit a shared snapshot of the checked payload, its origin ranges, draft identity and
  revision, and request ID. For these requests the shared snapshot is the pending-send retry
  record. Commit it and its range reservation in the draft transaction before dispatch.
  One range can be reserved by only one unresolved Send. A failure to record the
  snapshot leaves the draft intact and sends nothing. Send now has no draft snapshot.

  The shared snapshot reserves the submitted ranges. The exact server receipt is the
  authority for acceptance or refusal (TS-03.R99). Every loader, apply, autosave and composer submission
  checks snapshots from the shared record before admitting transfer ranges to the editable
  draft or outbound payload. Read receipt status outside the transaction, then recheck the
  record identity, revision and snapshots in the transaction. Recompute on concurrent change.
  A snapshot inserted before that transaction can never be ignored because a status read
  started earlier. The merge uses these outcomes:

  - Accepted: subtract the captured token ranges from live text, the stored draft and the
    log. Clear ordinary draft text only under the submitted-revision fence, preserving newer
    text. Persist the subtraction and snapshot removal together. If cleanup fails, the
    snapshot still fences its ranges for every tab, and the receipt still proves acceptance.
    The next writer applies the same subtraction before saving. Report the storage error and
    retry cleanup locally without a new Send.
  - Refused: remove the reservation and make its unconsumed ranges available again once.
    Give any ranges withheld from a saved draft a fresh merge revision in that transaction,
    so tabs that advanced their baselines while those ranges were reserved can still recover
    them. Restore the original draft when it is still current. Preserve newer text under
    the existing revision fence. If the originating draft was cleared or evicted, keep the
    pending attempt separately available until settlement. On refusal, retire its reservation
    without restoring old ranges into the replacement draft.
  - Unresolved or status unavailable: exclude the reserved ranges from editable text, merges
    and other Send requests. Preserve them with the exact snapshot. Unrelated edits and
    transfers can still save in a transaction that preserves that reservation. Show that the
    previous Send needs confirmation. Recheck on reload or invalidation. Explicit retry uses
    the same payload and request ID, including after interruption before the POST arrived.
    An accepted receipt needs only local cleanup, even if its later delivery is uncertain.
    A missing receipt, timeout, unreadable reply or rejection of a later attempt alone
    cannot release an ambiguous earlier dispatch. Use only the durable refusal for the
    exact ID to restore text once a POST may have started.

  Apply and autosave keep ordinary live edits and intersect tagged live characters with the
  current log's available ranges. Then prepend the new slot, if any, and remaining unseen
  ranges newer than the tab's baseline, newest first, excluding ranges already present by
  token and offset. Use FS-03.R90 separators and publish the new baseline only after the
  write commits. Keep every live or reserved range in the log for as long as it can be
  merged. Prune only exhausted token entries, after at least 24 hours and after the handoff
  lease. Within the same record identity, missing historical tags thus represent exhausted
  transfers. An arbitrarily stale writer discards those tags, retains its ordinary edits,
  and still finds newer unconsumed ranges by revision. If the draft identity changed after
  clear or eviction, import only the stale tab's ordinary unsent edits and reconcile
  transfer text from the current record. Legacy untagged text imports before queue handoffs
  become available. Never reintroduce old tagged text by prepending the whole saved draft.
- **R187 (implemented 2026-12-20) — One quota window projection on desktop and phone.** For
  FS-09.R100, the window view (share left, FS-20.R64 level, staleness, reset), the reset
  countdown and its minute tick are defined once in `ui/src/lib/quotaWindow.tsx`. Each shown
  reset also arms `useQuotaResetWake`, so staleness changes at the reset itself. The phone
  line, the phone project rings and the desktop disclosure all use it. `SubscriptionQuotaDisclosure`
  renders the desktop meter summary by default. The phone passes `variant="rows"` to keep
  R162's rows. The desktop meter reuses the context meter's classes, and the disclosure stays a
  native `<details>`. A `chat-header` container query decides the narrow form, so a docked
  reader narrows it like a small window does. A header holding Resume uses a wider cutoff. A document pointer-down listener and Escape close it while it is open,
  and it adds no request, motion, token or preference.

### 2.20 Conversation ownership across desktop and phone

- **R188 (UI implemented 2026-12-25, Go comparison verified 2026-12-29 under TS-01.R83) — Verify one interpretation of submission replies.** Extend R164 and
  R186. Keep independently authored, reviewed JSON examples in shared test data for
  TS-03.R74/R99. Each names the operation, relevant prior state, HTTP status and wire body.
  Compare real Go response writers against those examples before moving submission logic.
  Exercise the same examples through the UI client with separate expected feedback, draft
  action and recovery assertions. Neither implementation generates its own expected results.
  Preserve omitted fields, exact IDs, revisions, sequence boundaries, empty arrays and typed
  errors. Keep defensive client-only cases separate from reachable server replies.
  - Extend the existing delivery helpers into one pure interpretation used by the shared
    delivery and retry paths and applicable queue actions. Keep effects with their existing
    owners. Distinguish admission from provider consumption, held from assignment queued,
    and Steer from new turn. An accepted quota_pending takes precedence over unknown
    attachment delivery. Clear the matching submission and refresh recovery without an
    echo or resend prompt. Ordinary delivery_uncertain, release and definite refusal keep
    their distinct R164 recovery and retry behavior. Never infer refusal from a lost reply.
    Separate delivery evidence from R186 tracked Send admission. An unresolved transfer
    stays reserved. Later uncertainty cannot undo a confirmed admission.
    On both shells, an unresolved Steer reply keeps the original request ID for an exact
    retry. A definite Steer refusal clears its matching retry receipt, preserves the draft and
    files, and renews the draft ID only if the current draft still owns the refused request ID.
    The existing HTTP 500 `internal` Steer refusal has a fixed server message prefix
    (the agent refused this steered message). Use that prefix for text and media until a
    typed refusal is coordinated with TS-01.R83.
  - Preserve R163 desktop reconciliation, phone sequenced-only rendering, assignment notice
    timing and promotion of the exact hold. A successful promotion cannot clear unrelated
    composer input. Preserve conditional draft writes and matching attachment cleanup even
    when a newer draft arrives before settlement. Cleanup failure surfaces separately.
  - The examples live in `internal/server/testdata/submission_replies.json` and
    `components/chat/submissionReply.ts` interprets them. A receipt being withdrawn replies
    `released` and is never an accepted Send. A promoted Steer that replies `held` was not
    steered, so its pending row stays. Name a Steer's turn only when the reply carries it.

- **R189 (implemented 2026-12-25) — Share composer attachment draft ownership.** Extend R122–R123 with
  one agent-scoped hook used by Composer and AgentScreen. Reuse the existing draft index,
  attachment storage, subscriptions, addFiles and useDroppedFiles. Route picker, paste,
  drop and removal through the same current ordered selection, updated synchronously before
  another admission. Publish revision and recency through the existing write path once
  per edit. Restore and subscribe without losing an intervening edit. Ignore stale restore
  results and errors from replaced owners. Cancel preparation and release subscriptions
  on owner replacement. Within the same active drop queue, admit finished items against
  the latest selection and limits even if the person typed or removed a file meanwhile.
  Failed restore keeps the existing visible send block. Keep storage failure
  distinct from preparation failure. A storage warning describes the agent's current files in every
  composer showing them. It returns with them after switching agents, and a later saved edit clears it.
  When the draft index cannot be written, the page keeps the unsaved entries in memory, so returning
  recovers the files and eviction, removal and the 20-draft limit still apply. R164 alone submits and R186 retains its conditional
  handoff. Preserve the storage format, 20-draft limit and browser-local lifetime.
  Keep drag visuals, focus, editing, caret and IME in each shell. Share text synchronization
  only where desktop layout-effect and phone passive-effect ordering are proven equivalent.
  `components/chat/useAttachmentDraft.ts` owns this. Text synchronization stays in each shell.

- **R190 (implemented 2026-12-25) — Project the same events without a desktop store dependency.**
  Extract the existing normalization, folding, identity and delivery predicates from
  transcriptStore into a pure conversation module. Preserve incremental and replay parity,
  R86/R163/R184–R186, pending-event visibility and the existing legacy match for events
  without request IDs. Desktop owns buffered pushes and snapshot reconciliation. Phone
  owns window joining. Neither the pure projection nor its imports may depend on React,
  shell stores, network or DOM effects. Check this dependency direction automatically.
  `lib/conversation.ts` is that module, and `src/test/importBoundaries.test.ts` is the check.
  - Keep one R183 QuestionCard and questionForm. Supply live IDs (unknown differs from
    empty), disabled state, successful settlement and conflict refresh explicitly at the
    shell boundary. Remove desktop store and full transcript reads from the shared card.
    Desktop updates its own transcript and phone refreshes its own bounded view. Preserve
    immediate local resolution, pinned versus inline placement, in-memory unsaved answers
    across remounts, secret masking and server deadlines. A late result can settle only
    its original question. Check both shells without initializing the other shell's store
    for question handling. `components/chat/DesktopQuestion.tsx` is the desktop boundary. Its
    conflict refresh joins the open chat's ordered reconciliation, so events streamed during
    that read stay on screen. A released reader cannot republish its transcript, and a
    newer reader supersedes an older fallback read. Room attempts read back their own
    activity. After a 409, the card keeps answer and skip unavailable while the outcome
    is unknown. A failed read is visible and retry reads the outcome without replaying
    the answer or skip. The phone retains the closed state across tab changes and retries
    against the current bounded window.

- **R191 (implemented 2026-12-25) — Isolate phone history without changing read policy.** For FS-20.R13/R52
  and TS-13.R18/R28–R29, model window transitions separately from Query scheduling and DOM
  positioning. Track agent, revision epoch, history revision, anchor, contiguous pages,
  unshown prefetch, gap budget and current older or gap read identity. Live query refresh
  alone does not discard compatible pages. Reject obsolete completions including finalizers
  after cancellation. Keep the live query separate from the single older or bridge read.
  Preserve the 500/1,500 event windows, byte and split-message rules, one-page prefetch,
  unlimited deliberate paging, three-read gap fallback and off-window decision context.
  - Prove transition parity with deterministic interleavings before moving scheduling.
    Then keep fetch, abort, retry and foreground recovery in their existing phone lifetimes,
    and capture and restore the visible message around layout in the reader. Separate
    AgentScreen reader, selection, management and composer responsibilities only with
    evidence that tab, sheet, agent and reconnect transitions preserve their current mount,
    selection, focus and draft behavior. If the trial cannot preserve these boundaries,
    retain the tested orchestration and report the gap before proceeding.
  - `remote/history.ts` holds the pure transitions, `remote/usePhoneHistory.ts` the reads and
    `remote/useReadingPlace.ts` the page position. `remote/testdata/history-traces.json` was
    recorded from AgentScreen before the move, and `historyTraces.test.tsx` compares it.
  - Rows, the selection pencil, management and draft editing are separate modules.
    `screenLifetimes.test.tsx` covers what stays mounted. The reader and the composer's markup
    stay in AgentScreen, which owns their shared state.

- **R192 — Dispatch shell events in explicit order.** In desktop api/sse and
  phone remote/connection keep transport lifetimes, connection identity and reconnect
  policy local. Extract ordered feature handlers within each shell. Preserve desktop
  task_update invalidation of tasks and run details, room deletion cleanup and dependent
  refreshes, R168 unfiltered reconnect invalidation and transcript reconciliation.
  Preserve phone hydration revisions, stale-stream fencing, foreground ownership and
  revocation. Retain Query, Zustand and local state responsibilities. No new stream,
  asynchronous fan-out, phone exposure or shared history cache.
  The desktop stream owner calls feature handlers for query invalidation, room
  events and notifications. It keeps transcript reader ownership and reconnect
  reconciliation. The phone owner admits events from its current source and
  controls the hydration boundary. Phone handlers apply snapshot and live updates
  to the existing store before the owner publishes the connected state.

- **R193 — Share only equivalent desktop selection transitions.** Consume
  TS-04.R144–R145 provider evidence and eligibility rules. Keep unavailable, unverified and available
  distinct, check source restoration separately from target choice and leave qualification
  to the server. Compare desktop launch, resume and switch against server cases before
  sharing a pure selection transition. Extend to NewAgentModal and RunStartForm only for
  identical default, override and reset semantics. Preserve FS-14.R18/R80 per-assignment
  validation and frozen selections, R181 phone behavior and each form's submission shape.
  Where behavior differs, keep separate transitions and the comparison tests.
  New Agent and Switch runtime share the terminal target projection. Switch
  checks the direction and the saved terminal's Resume evidence separately.
  New Agent and pipeline setup share catalog default lookup and explicit
  backend/model resets. Each form owns when it applies defaults and what it submits.

- **R194 — Give the discussion the available desktop space.** For FS-12.R76
  and FS-21.R64 retain R87/R115's feature boundaries and slots. In ThinkTankPage use a
  compact header above a flexible discussion and a roughly 300px right rail, narrowing
  toward 268px at 1024px. Target about 1060px discussion width at 1440px with the reader
  closed. Bound the workspace to the available shell height. Let the entry list and rail
  shrink and scroll independently while the status and growing composer stay reachable.
  Preserve reading position and existing follow-latest behavior. When a reader leaves too
  little width, reflow the same goal and participant controls without remounting the draft.
  Use roomText's status and member projections. Keep the existing room action checks,
  confirmations and error ownership when moving actions into menus. Restore keyboard focus
  to the relevant trigger on dismissal.
  Reuse dashboard chat bubble geometry and spacing under the room hooks. Use R99's
  speakerSlot and semantic palette for initials, bubble fill/border and each card's leading
  edge. Derive a distinct operator treatment from existing skin roles. Preserve Markdown,
  code, diffs, activity, annotation selection and source identity. Keep technical content
  scrollable within its bubble. Verify FS-12.A46 with the existing rendered room fixtures.

- **R195 — Separate room addressing from workspace search.** For FS-21.R64
  extend R97's useAutocomplete with optional room source controls in its file and command
  groups. Keep RoomComposer responsible for the draft, selected workspace by agent id,
  mention ranges, command id and submission. Allow participant matches independently of
  the hook's nonempty source gate. Suppress file/command requests without an eligible source.
  Expose a reachable source choice even with zero matches or a failed lookup. On a switch
  or lost source, invalidate the old result list and keyboard selection immediately, keep
  the caret and trigger, and fence late results by source and current trigger.
  Derive one member label in roomText. Use it for the workspace choice, group heading,
  R97's qualify text, mention targets and MemberCard. Compare against every recorded member,
  including departed, deleted and judge members, so a departure never relabels the others.
  Start with the name. Add the project title if another member has that name, then add
  agent_id if the resulting labels still match. Missing or loading project titles therefore
  fall through to agent_id. Do not use a list position, because room reads give agents no
  roster order to resolve it. Qualify file, shared-file and command picks with the label of
  the source that supplied the result. The label becomes ordinary body text at insertion. A
  later switch, membership change or refused send never shortens or rewrites it. The existing
  body carries it to recipients with no wire change (INV §8).
  Return focus to the text input after selection. Preserve UTF-8 mention offsets and private
  composer defaults. Test FS-21.A46 including equal tokens from same-named sources, matching
  project titles, unloaded titles, the exact submitted body, reversed response order, source
  removal, keyboard-only selection, Escape and IME composition.

- **R196 — Share dialog layout and retain feature-owned edits.** For FS-12.R77
  extend the shared dialog presentation in components/ui with opt-in content widths and
  consistent header, scroll body and footer slots. Keep existing defaults. Reuse ConfirmDialog
  for Save and End. Apply wider variants to the Radix source list and two-column setup,
  retaining R115's viewport-relative menu placement, focus trapping and nested focus return.
  Use existing spacing and surface tokens across skins. Keep validation and pending/error
  state with each caller. Cover unchanged default dialogs alongside FS-12.A46.
  For FS-21.R65 keep ThinkTankSetupDialog's canonical ordered rows, project-first filtering
  and template load fencing. Filter eligible candidates without mutating selected rows.
  Commit one add by stable agent id. Use a shared pencil icon with an accessible row label.
  Edit a copy keyed by row identity, reuse launch and replacement validation and apply only
  confirmed changes. Preserve unrelated settings, instructions and order. Cancel discards
  the edit. Restore focus by row key or to the next available control after removal.
  Exercise FS-21.A47 including a cancelled replacement and template reuse.

- **R197 — Add summary fields to membership navigation.** For FS-21.R66 extend
  R126's ThinkTankTab rows using the existing useAgentThinkTanks summary. Reuse phase,
  control, hold and speaker labels with the room list, using active_attempts for concurrent
  speakers and total_remaining for the displayed ceiling. Render an ended dash independently
  of unused allowance. Wrap status, member links and counts within narrow panes. Preserve
  R126's routing and focus semantics. Verify FS-21.A48 without per-room detail requests,
  new persistence or changes to project and Archive cards.

- **R198 — The folder shape carries across strip remounts.** For FS-03.R146 each selection mounts
  the strip inside the newly selected view, so FileTabsReader keeps the previous selection and
  scroll offset for its successor. The new strip restores the offset, reveals the selection, then
  animates one glider element from the previous tab's box to the selected tab's, both measured in
  the new strip and clamped to the visible list. The glider sits outside the scrolling list so it
  can cross to the pinned tabs. At rest each selected tab owns its shape, so drag, scroll and
  resize need no shape tracking. The narrow form is a container query on the strip. A list
  width change reveals the selection, giving priority to a moved tab that still has focus.
  Scrolling the strip only updates its fades and remembered offset. Move actions extend the
  existing path menu. Menu and shortcut moves restore roving focus and reveal by tab ID after
  the reorder. This supersedes R145's desktop Move buttons and instant selection.

- **R199 — Message times derive from the turn projection.** For FS-03.R147 `messageTimes.ts` reads
  R100's turns and the recorded event times. It uses the initiating input before the first
  output. A delivered annotation uses its paired prompt's time and position. Live settlement
  and transcript replay retain the `steered` flag on a confirmed Steer. Steer and queued input
  carried into an assignment (`supplemental`) cannot start timing. A received mail record with
  `starts_turn` identifies a mail wake. For older received mail with a waking message, use its
  receipt only if no initiating prompt is present. Advisory notices and unpaired annotation
  records provide no duration. A turn with no known initiating input has no duration and uses
  its first dated visible event for the day line. TranscriptView passes each time to R171's
  action row and the day labels, keyed by turn, to TurnList. Other TurnList callers pass none.

- **R200 — One folder model behind both explorers.** For FS-05.R56 and FS-11.R12,
  `ui/src/features/explorer/tree.ts` builds one tree per listing from slash-separated paths, with
  counts and newest times summed up it, and owns joined folders, the trail, short search locations
  and relative times. `Explorer.tsx` owns the shared trail, names, icons, row keys and focus after a
  folder change. Each surface keeps its own data, rows and actions. The Files tab prefixes every
  tracked path with the place it belongs to, taking the longer of the working directory and shared
  root when one contains the other and comparing paths as spelled. Its folder, search and scroll
  live with the agent page, because the list unmounts while a file shows. Assistive technology
  receives each file name whole although its extension is drawn separately. A folder change slides
  the new list by 14px over 140ms, forward or back; opening, searching and reduced motion do not
  move. Verify FS-05.A35 and FS-11.A6–A8 at the desktop floor and in every appearance (INV §2/§13).

- **R201 — One card-status projection.** For FS-02.R91–R93, `ui/src/lib/cardStatus.ts` maps an
  `AgentState` to one status, label, time and reason; cards, header counts and the filter all use it.
  `agentStatus` and the per-state counts used elsewhere are unchanged. One shared minute clock
  refreshes durations. `useMarkReplyOpened` is the only caller of TS-03.R101's opened route and runs
  in the agent page, expanded card and phone chat while the document is visible. The shared stream
  worker keeps and replays `last_user_message` beside recency; a history result replaces it, and a
  revision keeps it until that result arrives. The tint is `oklch(from …)` with per-appearance
  `--ad-card-tint-*` tokens (FS-12.R78). Card `data-state` gains `new_reply` and
  `waiting`; the `preview` slot holds the work area. `:has()` limits equal rows to grids without
  taller cards.

- **R202 — One group order.** For FS-02.R94, `groupAgents` takes the project's `group_order` and is the
  only place that sorts groups; the grid, phone project page and sibling switcher pass it.
  `useGroupReorder` owns the held group, preview order and folding. It hides card areas instead of
  unmounting them, so open panes keep their state, and it is separate from the card drag context. The
  order is saved through TS-03.R102 with an optimistic project-cache update, one write at a time.
  Movement animates 180ms and not under reduced motion.

## 3. Interfaces & data shapes

### 3.1 Cascade and file contract

```css
/* styles/index.css — declarations/imports shown logically */
@layer ad-reset, ad-tokens, ad-base, ad-components,
       ad-features, ad-integrations, ad-skins;
```

```text
ui/src/
  assets/fonts/                  bundled core fonts + licenses
  components/shell/ChuckMark.tsx
  components/ui/                 small behavior-transparent presentation primitives
  presentation/
    contract.json                versioned public visual tokens/hooks/slots/states
    integrations.ts              syntax/diff/xterm adapters
    resolveColors.ts             computed colors for canvas-backed integrations
  styles/
    index.css                    sole entry + cascade order
    foundation.css              reset, @font-face, element baseline
    tokens.css                  raw + semantic core values
    base.css                    shell-independent document/content rules
    components/*.css            shared presentation primitives
    features/*.css              surface composition
    skins/*.css                 declared built-in skin palette/hook overrides
    integrations.css            third-party DOM adapters
  scripts/check-presentation-contract.mjs
ui/presentation-exceptions.json
ui/AGENTS.md
```

The final exact subdivision inside `components/` and `features/` follows ownership; a file must not
become another cross-product catch-all.

### 3.2 Core value contract

The implementation pins these starting values in `tokens.css`; semantic aliases, not raw names, are
the future-skin contract.

| Role | Value |
|---|---|
| Canvas / surface / raised | `#f2f0e9` / `#faf9f5` / `#ffffff` |
| Ink / text / muted | `#15171a` / `#25282d` / `#686d73` |
| Line / strong line | `#cbc7bd` / `#25282d` |
| Primary accent / secondary accent / highlight | `#315c4b` / `#2457f5` / `#dfff4f` |
| Primary accent ink / brand accent | `#faf9f5` / `#ff5a36` |
| Busy / idle / waiting / done / error / unknown | `#c97900` / `#66717a` / `#2457f5` / `#16845b` / `#c93636` / `#93989d` |
| Technical background / surface / text / muted | `#171a1f` / `#22262d` / `#f2f0e9` / `#aab0ba` |

Spacing uses a 4px base with named steps `1, 2, 3, 4, 6, 8, 12` (4–48px). Core radii are 2, 6,
10, and 16px; signature surfaces use an asymmetric small corner rather than uniform pill geometry.
Borders are 1px/2px. Shadows are crisp and bounded (`1px` keyline or `4px` offset) rather than
diffuse floating-card shadows. Gradients, `backdrop-filter`, and decorative glow are not core values.

### 3.3 Stable presentation hooks

```html
<article data-ui="agent-card" data-state="waiting_input">
  <header data-slot="header">...</header>
  <div data-slot="metadata">...</div>
  <div data-slot="context">...</div>
</article>
```

The exact hook list is curated in `contract.json` from the surfaces named by FS-12; arbitrary
descendants are not public skin hooks. Component state comes from existing props/Radix data
attributes and is never parsed back from CSS.

The public `toast` state list includes the FS-14 `pipeline_needs_attention` and
`pipeline_completed` notification categories; they reuse the existing toast hook and do not create
a pipeline-specific presentation authority.

The dependency direction is:

```text
bundled fonts/assets
        +
raw core values → semantic values → shared component construction → feature composition
                                                              ↘ third-party renderer adapters

built-in skin: approved semantic overrides + scoped hook rules + decorative assets
```

### 3.4 Contract/exception manifest shapes

```jsonc
{
  "version": 2,
  "skins": ["sky-grove"],
  "tokens": ["--ad-surface-canvas", "--ad-text-primary"],
  "components": {
    "agent-card": {
      "slots": ["header", "metadata", "context"],
      "states": ["busy", "idle", "waiting_input", "done", "error", "unknown"]
    }
  },
  "decorative_slots": ["app-mark"]
}
```

```jsonc
[
  {
    "file": "src/components/grid/ContextBar.tsx",
    "rule": "inline-style",
    "reason": "Width is live context usage data, not presentation configuration"
  }
]
```

Manifests are declarative build/test inputs only; production does not fetch or interpret them.

### 3.5 Appearance state and CSS shape

```text
GET /api/config → React Query config cache → effective built-in id → <html data-skin="sky-grove">
                                            ↘ Core: remove data-skin

Settings mutation → optimistic cache/root marker → PUT /api/config
                  ↘ failure: restore prior cache/root marker + visible error
```

```css
/* styles/skins/sky-grove.css */
@layer ad-skins {
  :root {
    /* private --ad-sky-grove-* palette values; inert until mapped or previewed */
  }

  :root[data-skin="sky-grove"] {
    /* one raw Sky & Grove palette mapped onto approved --ad-* semantic tokens */
  }

  :root[data-skin="sky-grove"] [data-ui="agent-card"] {
    /* optional hook-scoped construction/decorative override */
  }

  [data-ui="config-editor"][data-variant="appearance"] [data-preview-skin="sky-grove"] {
    /* compact inactive preview reads the same private palette */
  }
}
```

The Go config validator, frontend effective-id allowlist, manifest, and checker fixtures carry the
same finite ids and are guarded in lockstep. This duplication is the explicit cross-language API
boundary; the manifest remains the visual contract and arbitrary ids never become CSS selectors.

## 4. Invariants

- **INV §3 — Forms merge, never replace.** Styling/extracting primitives around seeded config forms
  cannot change submit timing, default normalization, or merge-preserve behavior.
- **INV §8 — Errors surface.** Visual restructuring cannot swallow or detach mutation errors from
  the controls that currently surface them.
- **INV §9 — PTY framing.** Terminal presentation changes never modify xterm's binary-keystroke /
  text-resize WebSocket contract.
- **INV §10 — Ship every promised surface.** The visual matrix and browser review cover every
  FS-12 surface, including dense settings and third-party renderers.
- **INV §11 — Null-hostile collections.** Presentation primitives do not weaken API-boundary
  normalization or mocks.
- **INV §13 — Every literal class resolves.** R17–R20 automate and extend the existing binding rule;
  visual tests supplement rather than replace it.
- **R26** — Presentation code has no authority over product state. Removing every
  future skin override and every decorative asset must leave the core application structurally
  complete and behaviorally unchanged.
- **R27** — There is exactly one definition path for each public token and hook. A
  second token file, parallel component theme object, ad-hoc provider, or undocumented override
  mechanism is architecture drift and fails the contract checks where mechanically detectable.
- **R28** — Maintenance checks are part of the delivery contract, not optional review
  guidance. An implementation is incomplete if a rule is documented but neither automated nor
  explicitly identified as a browser-only visual check.

## 5. Deviations & open decisions

- R133–R136 shipped 2026-10-17. `PhoneSheet` gained `actions`/`initialFocus` and restores focus
  when its owner unmounts it (Radix skips close-focus handling then). The browser journey uses a
  stubbed API rather than a fake-provider server; server behavior is covered by the remote-chain
  Go test. Paired-device selection/keyboard gates remain owed (FS-13.A19–A21).

- **File reader, implemented 2026-10-17:** R127–R132 implement FS-03.R92–R97. They replace
  R53/R57/R112's automatic sizing/no-measurement constraints only in the full desktop workspace,
  and R57's no-context constraint only for focused menu placement (`MenuPortalContext`). The
  existing room file loader, dashboard navigation, phone composition, server read authority,
  sanitization and annotation retention remain governed by their existing requirements.
  The file reader journey checks R131's plain block wrapping and highlighted code scrolling.
  Seams: `AgentStage.tsx` (allocation, dividers, the only inline-style exception),
  `readerLayout.ts` (allocation), `ReaderWorkspace.tsx` (read/tray owners, Focus file),
  `useFileReader`/`FileViewerView` and `useAnnotationDelivery`/`AnnotationTrayView`. When the
  stage overlays the tray it renders in the transcript region's existing overlay (stage
  `trayOverlay`), which also spans that region instead of its zero-width trailing track.

- R123 was approved 2026-10-12 and implemented 2026-10-13. Verification: the full UI suite passes
  (805 tests in 88 files); rendered desktop checks cover Core, Sky & Grove and Studio and Core phone
  checks cover 360/390/430px. The journeys cover archive, dashboard pane, picker/drop/paste,
  thumbnails, modal keyboard/focus behavior, recovery and newer
  draft races. Embedded desktop and authenticated TLS test-phone journeys pass. Physical-phone and
  real-tailnet operation are not claimed.

- FS-12.R52–R59/A26–A31 and R74–R79 define the approved 2026-09-28 shared-layout upgrade.
  Its shipped requirements above own the shared structure and presentation checks, with the
  superseded preservation/oracle clauses explicitly scoped. No persistence, protocol, security,
  retention or external-skin decision is changed.

- **Selected architecture: layered plain CSS.** CSS Modules plus a React provider were rejected
  because hashed implementation classes weaken rich skin overrides and a provider makes the core
  resemble a default theme. Runtime CSS-in-JS was rejected because it adds dependency/runtime cost
  and a broad rewrite without current runtime skin behavior. Reversing this choice is a TS-08
  architecture change.
- R30–R36 define selection and persistence only for the bundled Sky & Grove skin. Discovery, external
  packaging, compatibility negotiation beyond the in-repository manifest, third-party skin trust,
  and arbitrary skin code remain future features. The version-2 manifest stays an internal
  compatibility seam, not a promise that external skins can be loaded.
- Browser pixel-diff infrastructure is not added by this change. Deterministic visual fixtures,
  browser screenshots, the contract fixture, style lint, and existing behavior tests provide the
  acceptance evidence; adopting stored pixel baselines can be designed separately if manual visual
  comparison becomes unreliable.

- **Corrected, not extended: the sortable clause in R43.** As first written it said an expanded id
  leaves its `SortableContext`; the shipped grid keeps it, for the reason FS-02.R47 states. The
  requirement now records the shipped truth so a later reader does not "restore" the removal and
  reintroduce neighbour previews computed over a layout that is not on screen.
- **Empty space beside a pane is chosen over card movement.** R45 accepts that collapsed cards
  sharing an expanded pane's grid row sit at the top of a tall row. `dense` packing and a fixed
  `grid-auto-rows` with a multi-row span would both fill that space, and both were rejected because
  they reassign the cells of the cards after the pane. A masonry-style layout is not available.

- **The annotation tray's docked form is a registered component and a CSS state, not a
  `data-variant`.** R53 exposes the docked form and its collapsed strip through the curated contract.
  The collapsed strip is `data-state="collapsed"`/`"expanded"` on the registered `annotation-tray`
  component, but the docked-versus-overlay form deliberately carries no `data-variant`: nothing in
  the client knows which form is on screen, because the choice is a container query and R53 forbids
  measuring. Setting a variant would require the `ResizeObserver` the same requirement rules out, so
  a skin hooks the docked form through the container query it already lives in.

- **Automatic expansion is deliberately not driven by notifications.** R49 rejects reusing the
  `notification` stream that already computes the same transition on the server, because that stream
  is mute-filtered and is never replayed to a reconnecting tab. The cost is one client-side
  comparison against a per-grid record of last observed states; the benefit is that a person
  silencing a toast does not silently change what the dashboard opens.

## 6. Traceability

- Think Tank desktop (R194–R197): `ui/src/features/thinktank/`,
  `ui/src/components/chat/autocomplete.tsx`, `ui/src/components/ui/ConfirmDialog.tsx`
  and the room-render matrix.

- Entry/build and cascade authority: `ui/src/main.tsx`, `ui/vite.config.ts`, `ui/package.json`,
  `ui/src/styles/index.css`, TS-06.R3–R5.
- Core visual source: `ui/src/styles/{foundation,tokens,base,integrations}.css`,
  `ui/src/styles/components/`, `ui/src/styles/features/`.
- Appearance bridge and finite built-in allowlist: `ui/src/features/appearance/`; bundled skin:
  `ui/src/styles/skins/sky-grove.css`.
- Shared construction, public hooks, and local assets: `ui/src/components/ui/`,
  `ui/src/presentation/contract.json`, `ui/src/assets/`.
- Third-party renderers: `AssistantText.tsx` (`react-syntax-highlighter`), `DiffBlock.tsx`
  (`react-diff-viewer-continued`), `TerminalTab.tsx` (xterm.js),
  `chat/renderers/{MermaidDiagram.tsx,mermaid.ts}` (Mermaid plus DOMPurify, R40),
  `ui/src/presentation/{integrations,resolveColors}.ts`.
- Data-driven inline styles retained by R14: `AgentCard.tsx`, `CardGrid.tsx`, `ContextBar.tsx`,
  `CardContextMenu.tsx`, `ProjectForm.tsx`, `ProjectsEditor.tsx`.
- Maintenance contract: `ui/AGENTS.md`, `ui/presentation-exceptions.json`,
  `ui/scripts/check-presentation-contract.mjs`, `ui/scripts/check-presentation-contract.test.mjs`,
  `ui/stylelint.config.mjs`, `ui/scripts/stylelint-config.test.mjs`.
- Deterministic visual evidence: `ui/src/presentation/VisualMatrix.tsx`,
  `ui/src/presentation/contract-fixture.css`, `ui/src/presentation/VisualMatrix.test.tsx`; the route
  is development-gated in `ui/src/routes.tsx` and absent from production bundles.
- Selection and live-renderer regressions: `ui/src/features/settings/AppearanceEditor.test.tsx`,
  `ui/src/features/appearance/AppearanceRoot.test.tsx`, `ui/src/components/chat/TerminalTab.test.tsx`.
- R179: `ui/src/remote/pullUpRefresh.ts`, `ui/src/remote/pullUpRefresh.test.tsx`,
  `ui/scripts/phone-render.mjs --refresh-check` (native Chromium touch input with stubbed APIs).
- R181: `ui/src/remote/NewAgentForm.tsx`, `ui/src/remote/NewAgentForm.test.tsx`,
  `ui/scripts/phone-launch-runtime-journey.mjs`.
