# Annotation typing scroll investigation — 2026-12-23

Unit: **ANNOTATION-TYPE-SCROLL-1**. Source: `6e084b23`.
**Confirmed defect and sizing mechanism; probable incident attribution.**

## Report

Operator: “if you have lots of annotations (enough to create a scroll), then when
you type a box outside the view it always bumps your scroll up, even if you
scroll down as soon as you type something it jumps back up”. Desktop versus phone,
browser/device, running build, exact field contents and incident logs were not
supplied. A surface clarification was requested; investigation exercised both
desktop and phone entry points independently. No original-device receipt exists.

## Reproduction and distinguishing control

An isolated loopback Vite server rendered the current application source in
Playwright Chromium, with all API traffic and the event stream mocked. It did
not connect to or mutate the operator's running dashboard. The real annotation
store held 15 drafts, each containing eight instruction lines. Viewports were
1600×800 desktop and 390×800 phone. Focus the final instruction, place the caret
at the end, then scroll its enclosing panel down and type individual characters.
The script records panel geometry, field geometry, focus ownership and every
programmatic focus call during typing.

| Case | Panel scrollTop before → after typing | Result |
| --- | --- | --- |
| Phone, unmodified source | 4855 → 4715, then 4856 → 4716 after scrolling down again | Repeated 140px upward jump |
| Phone, browser-only sizing control | 4856 → 4856 on both repeated attempts | Stable |
| Desktop, unmodified source | 5225 → 5215 on first visible-caret input | 10px adjustment; large repeated jump not reproduced in this desktop fixture |
| Desktop, browser-only sizing control | 5225 → 5225 | Stable |

The phone field starts about 285px from the top, with 204px client height, on
the first large jump. The field is visible before typing. The final height and
panel scrollHeight remain unchanged by that keystroke. This distinguishes the
defect from an appropriate scroll to reveal an off-screen caret or genuine
content growth. The control sets each textarea's inline min-height to its
already-measured height in the test browser, preventing a transient shrink while
leaving the source measurement function running. It is a diagnostic control,
not a proposed product repair: freezing a minimum would break shrinking.

The same instruction stays focused throughout; zero programmatic focus calls
occur during typing. Repeated autofocus is therefore excluded in this fixture.
Earlier exploratory runs with a middle field also observed native caret reveal
when the field had been deliberately scrolled away; that observation alone was
not used to establish the defect. Incomplete API fixtures were corrected before
the recorded successful run.

## Cause and contract

`ui/src/components/ui/AutoGrowTextarea.tsx`'s `fit` writes `height: auto`, reads
layout (`scrollHeight`, `offsetHeight`, `clientHeight`), and restores an explicit
height. It runs on native input and again in a layout effect on every render.
The forced measurement temporarily shrinks an expanded field. Browser scrolling
can change during this intermediate layout and is not restored when the final
height returns. The phone and desktop annotation fields both use this component;
editing one draft also rerenders the other fields in the list.

FS-13.R18/R20 and R29 require usable scrollable annotation editing. FS-02.R66
and TS-08.R88 require shared content-based growth and shrinkage. INV §§2/13/17
apply to the shared helper and browser-only geometry. `AutoGrowTextarea.test.tsx`
simulates heights in jsdom and cannot catch real ancestor scroll changes. Explicit
acceptance for repeated typing with a long annotation batch is a coverage gap;
the core editing defect is separate from that gap. FS-13.R33's focus requirement
is relevant to the alternative cause, but focus did not change here.

History inspection found no later repair through `6e084b23`; the shared component's
last change is `8e063752` (2026-10-07). This is separate from second usability pass
**ANNOTATE-FOCUS-1**, which concerns initial visibility when mounting a draft.

## Routing and verification

**Must fix**, **medium**: repair shared measurement so repeated input preserves
the surrounding reader position when the caret is already visible, while keeping
normal caret reveal, content growth/shrink, maximum-height behavior and hidden-field
measurement. Verify phone and desktop annotation batches, overall instruction and
representative other consumers. Do not fix this with repeated focus or an always
frozen textarea height. Chromium evidence does not qualify Safari or physical
iPhone/Android keyboard behavior; those remain verification limits.

**Fix model:** medium — Codex Sol 6.1/6.2 or Claude Opus 5.5.
Next owner: `/fix ANNOTATION-TYPE-SCROLL-1`. No human decision blocks that repair.

Evidence: shared resources `annotation-scroll-investigation/probe.mjs`,
`results.json`, `last-field-baseline.json`, browser screenshots and the retained
run log. The harness asserts the current failure and stable diagnostic control;
it is not a passing regression for repaired behavior. `node --check` passed.
Documentation closure is recorded in the handoff. Product and specifications
remain unchanged; no skipped product test was added.
