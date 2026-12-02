# Mobile full-screen file reader

**State:** In progress — implemented at `2d5572fc`, awaiting review

User-approved direction: the full-screen reader mockup, with transcript file links opening it.

Requirements: FS-20.R56/A28; TS-13.R22; preserve FS-03.R101–R106 saved tabs and
the existing remote read authority. Use the existing file reader in a native modal dialog,
with Back, filename and File options in a compact header. File options contains saved tabs,
reload, display mode and annotation; ordinary metadata is disclosed there. Back dismisses
the reader and returns to the originating transcript or list without closing the saved tab.
Assistant transcript file links and diff headings open this same reader, retaining cited lines.
Refused reads remain reader errors. No new endpoint, remote permission or editing capability.

Verification: AgentScreen component integration, full UI suite and build, spec/style checks,
and `ui/scripts/file-tabs-journey.mjs` phone section at 360/390/430px in each appearance.
Browser fixtures exercise real UI with stubbed HTTP; physical-phone and paired-device
acceptance remain separate gates.

Implementation evidence (2026-12-02):

- `make check-specs`, `npm run check:styles`, `npm run build`, and `make embed` passed.
- Full UI suite: 136 files, 1,479 tests passed. Final AgentScreen rerun: 75 tests passed.
- Chromium phone journey passed at 360/390/430px in Core, Sky & Grove, Studio and
  Boring Night. The full matrix hit one screenshot timeout at Boring Night 390px;
  that whole 22-check journey passed on retry. Core 360px also passed a final rerun.
  Content measured 783px beneath the 61px header in an 844px viewport.
- Desktop Core 1024px smoke: 20/24 checks passed, including layout, modes, reading position,
  tabs and keyboard focus. Four read-count assertions failed because A was read twice on initial
  opening in the StrictMode fixture. Cause is unconfirmed; no desktop read behavior was changed.
  See `/Users/mcnoam/.chuck/project-resources/agentdeck-20261007t221535z/mobile-reader-desktop/report.json`.
- Evidence: `/Users/mcnoam/.chuck/project-resources/agentdeck-20261007t221535z/mobile-reader-final/`
  (screenshots by appearance and width). HTTP/event fixtures are stubbed; real-provider,
  authenticated paired-device and physical-phone behavior are not claimed.
- Existing unrelated edits in `docs/ideas.md` and `docs/specs/features/FS-03-chat.md`
  were preserved and excluded from this unit.
