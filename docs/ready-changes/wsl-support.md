# Run Chuck in Ubuntu on WSL 2

**State:** In progress — [review](../features/HANDOFF.md#run-chuck-in-ubuntu-on-wsl-2)
and [Windows walkthroughs](../features/ACCEPTANCE-GATES.md#wsl-2) pending

**Why:** The operator approved Windows 11 browser access to Chuck running in Ubuntu
24.04 and 26.04 LTS on WSL 2, on both x64 and ARM64.

**Relevant requirements:** [FS-10.R34–R37 and A20–A21](../specs/features/FS-10-macos-installation.md#ubuntu-on-windows-subsystem-for-linux),
[TS-06.R45–R47](../specs/tech/TS-06-build-test.md#ubuntu-on-wsl-2),
[TS-01.R55](../specs/tech/TS-01-architecture.md#dashboard-ownership-across-wsl-restarts),
FS-01.R20–R21/R54, FS-22.R4, TS-02.R54, TS-04.R71/R75, TS-05.R1/R23,
TS-09.R13 and INV §§1–2, 4–6, 8–10, 12, 14–15, 17, 20, 22–24.

## Outcome

Install and run Chuck inside one Ubuntu distribution. Open its verified loopback
address from a Windows browser, use Linux agents and recover after WSL stops.

## Included work

Build on [Ubuntu support](ubuntu-support.md). The Ubuntu artifacts and installer are
required for packaged acceptance. Reuse their release process and update recovery.
Document setup, project paths, sign-in and restart. Verify Linux provider resolution,
dashboard ownership and Windows browser access. Exclude WSL 1, Windows 10, Windows
binaries, launchers, automatic startup and qualification of Windows-mounted storage.

## State and ownership

| Event | Next state and owner | Observable result |
| --- | --- | --- |
| Start or restart in the selected Ubuntu home | The admitted server owns the live dashboard record. A competing start leaves it intact. | Verified Linux address and actual port, or startup diagnostics. |
| Windows cannot reach a ready server | The same Ubuntu server remains active. | Local troubleshooting and an alternate port for the next start. No network changes. |
| Browser closes or reconnects | The server retains runtime and task ownership. | Reconnecting reads current state without replaying input. |
| Dashboard Stop or unexpected exit | Stop targets only the proven process. Exit releases its claim. Ambiguous ownership blocks signals and replacement. | Confirmed exit or recovery guidance. A late cleanup cannot remove a successor. |
| Distribution terminates or Windows restarts | Live processes end. Persisted history, release selection and task records stay in Ubuntu. | On manual restart reconcile stale rows and recover existing work under its recorded owner. |
| Update interrupted by shutdown | Ubuntu's verified writer retains the durable release intent. | Check reports the selection. Recovery settles one transition under TS-06.R39/R42. |

## How we will know it works

Run [completion checks](../features/CHECKS.md) and TS-06.R47. Record FS-10.A20–A21
on the four Windows and Ubuntu combinations. Keep Linux fixtures, Windows browser
results and authorized provider evidence distinct. Use only disposable test
distributions for interruption checks.
