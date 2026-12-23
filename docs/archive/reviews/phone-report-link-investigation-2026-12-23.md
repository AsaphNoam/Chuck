# Phone report link investigation — 2026-12-23

Unit: **PHONE-REPORT-LINK-1**. **Confirmed defect; probable incident attribution.**
Source revision: `7d20e14d`. Investigation only; product and requirements unchanged.

## Report and incident evidence

Dashboard annotation mail `m_c2ec08` quotes transcript event 3103, “Full report,
evidence and coverage limits”: “/investigate-bug This link isn't clickable on
mobile, it gives the agent isn't tracking this file error”. No device/browser
version or screenshot was supplied. Physical-phone reproduction was unavailable.

A bounded Chuck history read identified agent `a_2973a1` (Big Usability Review)
and the exact Markdown destination:
`/Users/mcnoam/Projects/AgentDeck/docs/archive/reviews/usability-review-run-2026-12-22.md`.
Read-only inspection of the live SQLite database found that agent's tracked row:

| Field | Value |
| --- | --- |
| `path` | `docs/archive/reviews/usability-review-run-2026-12-22.md` |
| `abs_path` | `/Users/mcnoam/Projects/AgentDeck/docs/archive/reviews/usability-review-run-2026-12-22.md` |
| session `cwd` | `/Users/mcnoam/Projects/AgentDeck` |

The report exists and is tracked. This is a spelling mismatch, not an absent
tracking entry. `dashboard.log` records remote GET `/api/sessions/a_2973a1/files`
200 at 07:36:17.479 +02:00, GET `/api/sessions/a_2973a1/file` 404 at
07:36:17.603, and another files GET 200 at 07:36:17.612 on December 23.
The annotation was accepted at 07:38:40 +02:00. Logs omit the query and response
body, so they corroborate the incident but cannot prove which path caused that
particular 404. Runtime version was not independently captured.

## Distinguishing reproduction and cause

The existing phone `AgentScreen.test.tsx` harness was temporarily extended with
the exact link and relative tracked row, using the server's documented exact-path
policy in MSW. Activating the transcript link opens a reader, sends the absolute
path and displays “that file is not tracked by this agent”. Returning to Files
and opening the relative tracked row successfully displays the report text.
Thus activation works; the read fails after activation.

`AgentScreen.tsx`'s `trackedSpelling` compares only `pathKey` values.
`features/fileTabs/model.ts`'s `pathKey` removes `.` and repeated separators but
deliberately preserves absolute versus relative spelling. `openTranscriptFile`
therefore retains the original absolute path. `GET /files` exposes the tracked
`path`, not `abs_path` or the session working directory. The remote filter in
`internal/server/remote_routes.go` requires the query to equal the indexed path
and correctly refuses the absolute request. Project shared-resource admission
does not apply to a repository report.

The existing server `TestRemoteTrackedFileRead` explicitly expects rejection
of an absolute spelling when only the relative spelling is tracked. A repair
must preserve the narrow file-read boundary; do not simply make arbitrary
absolute paths remotely readable. Inspect saved descriptors and Reload as well
as first activation, and preserve line citations.

## Requirements, checks and routing

FS-20.R37/R56 promise access to the agent's tracked files through the phone
reader. TS-13.R22 requires aliases to read using the tracked spelling and keeps
the server query byte-equal to that spelling. INV §§2/10/14 apply to the transcript
versus Files entry points and the remote file boundary. FS-03.R64's unrestricted
desktop read authority does not extend to the phone. Explicit acceptance coverage
for absolute-to-relative tracked aliases is missing; record that coverage gap
separately from the confirmed normal-use defect.

Temporary harness run: two tests passed (the new incident reproduction and the
existing `./docs/a.md` alias test). The reproduction asserts current broken
behavior, not repaired behavior. Its patch and output are retained in shared
resources under `phone-report-link-investigation/`; the temporary edit was removed.
No browser geometry or physical-device claim is made. The existing
`go test ./internal/server -run '^TestRemoteTrackedFileRead$' -count=1` passed
with `CHUCK_RUNTIME_ROOT` unset, `GOFLAGS=-p=1` and an isolated writable GOCACHE.
`make check-specs`, the handoff report-link check and `git diff --check` passed.

History inspection through `7d20e14d` found no later repair. Next owner: `/fix`
on **PHONE-REPORT-LINK-1**, including a successful transcript-link regression
and retained untracked/cross-agent/symlink refusals. **Fix model:** medium —
Codex Sol 6.1/6.2 or Claude Opus 5.5.

Immediate workaround: on that agent, open **Files**, then **Open file** for
`docs/archive/reviews/usability-review-run-2026-12-22.md`.
