# MOBILE-QUESTION-ANSWER-1 — answered question layout on mobile

Investigation on 2026-12-29, source `651fd180` (HEAD advanced to `74209959`
during the investigation; the affected component and CSS did not change).
**Fix model:** trivial/easy — cheapest advertised capable model.

Report: “answering an agent question on mobile looks janky”. The supplied phone
screenshot shows a Codex asynchronous question already marked ANSWERED. The
long waiver question occupies the left side while its recorded answer wraps
one character per line on the right, making the card extremely tall. Entry point:
phone agent conversation after answering. The status bar suggests Android;
exact device, browser, CSS viewport, zoom, served Chuck revision and runtime logs
were not supplied. The visible v0.32.0 text is question content, not build evidence.
Only the answer prefix is visible; the reproduction uses a synthetic suffix.

**Must fix. Confirmed defect; probable incident attribution.**
`ui/src/components/chat/renderers/QuestionCard.tsx:54` renders recorded answers
through `ResolvedQuestion`: each field title is a `dt`, its answer a `dd`.
`ui/src/remote/ConversationRows.tsx:22` uses that component for resolved phone
questions. In `ui/src/styles/features/agent.css:2233`, the answers `dl` uses
`grid-template-columns: auto minmax(0, 1fr)` with `display: contents` field
wrappers. The title track has no cap; a sentence-length title takes all available
space and the answer track can collapse to zero. `dd` has `overflow-wrap: anywhere`,
so its visible text paints one character per line even with no allocated width.
The <=480px rule adapts the outer pending form grid but leaves this inner grid
unchanged. This is a layout allocation failure; no lost answer or failed submission
was established. The screenshot already shows accepted resolution.

Governing requirements: FS-03.R126/R129 require read-only submitted values on
resolved cards, FS-20.R63 requires the same outcomes and phone presentation at
360px, and TS-08.R183/R190 share the question component across shells. INV §§13/17
require rendered geometry and a distinguishing check. These requirements cover
the failure; no separate requirement gap was identified.

The grid originated in `c4ba5e00` (2026-12-02). History and the current diff show
no subsequent repair to this rule, including the later async action changes.
Because the reported served revision is unknown, history cannot establish an
incident-specific regression interval.

Rendered evidence uses the current real `ResolvedQuestion`, complete phone CSS
import cascade and embedded repository fonts in isolated Chromium 1243 on macOS.
The harness bundles the component with esbuild and React from an existing isolated
verification checkout after shared `ui/node_modules` disappeared during concurrent
work. It bypasses API, transport, transcript projection, submission and phone keyboard;
it is a component layout reproduction, not an end-to-end phone acceptance run.
No product or spec files were changed.

| CSS viewport | Long-title answer width | Card height | Single-column diagnostic answer width / card height |
| --- | --- | --- | --- |
| 360px | 0px | 1041px | 286px / 271px |
| 390px | 0px | 1041px | 316px / 253px |
| 430px | 0px | 1008px | 356px / 220px |

Controls: replacing the long title with “Waivers” yields answer widths of 222,
252 and 292px at those widths. Keeping the long title and changing only the
answers grid to one bounded column plus title wrapping restores readable layout.
No horizontal document overflow occurs even in the broken case: an overflow-only
test would miss the failure. A 1024px viewport with the phone shell still capped
at 480px also reproduces it; this is not desktop-shell qualification.

Evidence is in shared project resources `mobile-question-answer-1/`:
`reproduce.mjs`, `measurements.json`, and `baseline-*.png` / `control-*.png`.
The 390px baseline screenshot visually matches the reported character column.
The control is injected only in the probe, not proposed as a complete verified fix.

Route `/fix MOBILE-QUESTION-ANSWER-1`: bound title allocation or stack each title
above its answer at narrow card widths. Include long titles, long and unbroken
answers, multiple fields, secret masking, and short labels in real-browser checks
at 360/390/430px and a narrow desktop pane. Assert readable answer geometry and
retained label/value association rather than only DOM text or page overflow.
Product repair, regression coverage and full UI closure remain for the fix owner.

**Undetermined:** the screenshot's exact served CSS and computed grid widths.
Capturing its build revision and `dl`/`dt`/`dd` computed geometry would establish
whether the reproduced track collapse caused that specific incident. A physical
Android run remains unperformed; it is not needed to establish this CSS defect.
