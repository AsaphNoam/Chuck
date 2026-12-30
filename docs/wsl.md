# Run Chuck in Ubuntu on WSL 2

Run Chuck, Git and your agents in one Ubuntu distribution. Use a Windows browser for
the dashboard. These instructions target Windows 11 on x64 or ARM64 with Ubuntu 24.04
or 26.04 LTS. They require Chuck v0.31.0 or later.
Windows walkthroughs are still pending.

## One-time setup in Windows PowerShell

Already using Ubuntu on WSL 2? Skip installation and check your distribution below.
Otherwise follow [Microsoft’s WSL setup](https://learn.microsoft.com/windows/wsl/install).
Open PowerShell as administrator, choose an available Ubuntu version and install it.
For example, if the list includes Ubuntu-24.04, run

```powershell
wsl --list --online
wsl --install -d Ubuntu-24.04
```

Restart Windows if prompted. Launch the distribution and create your Ubuntu username
and password. Chuck never installs or configures WSL. **Removing the distribution
can delete your projects, history and credentials.** Back up important data first.

## Choose the distribution in PowerShell

In an ordinary PowerShell window, check the exact name and that the **VERSION**
column says **2**. Use that name and your Ubuntu username every time you return.
For example, for user `alex` in `Ubuntu-24.04`, run

```powershell
wsl --list --verbose
wsl --distribution Ubuntu-24.04 --user alex
```

## Install in the Ubuntu shell

Check that you have the intended account, Linux home, Ubuntu release and CPU
(`x86_64` or `aarch64`). A shell opened from Windows may start on a Windows drive.

```bash
cd "$HOME"
whoami
printf '%s\n' "$WSL_DISTRO_NAME" "$HOME"
grep -E '^(ID|VERSION_ID)=' /etc/os-release
uname -m
```

Install missing [Ubuntu prerequisites](../README.md#ubuntu) such as curl and Git.
Run the ordinary Ubuntu installer as that user, without sudo.

```bash
curl -fsSLo install.sh https://github.com/AsaphNoam/Chuck/releases/latest/download/install.sh
chmod u+x install.sh && ./install.sh
```

The application and its update locks live under `~/.local/share/chuck`. Configuration
and history live in `~/.chuck`. Keep both on the Linux filesystem. The examples use
the default locations and work without loading a shell profile. If you customized
`CHUCK_APP_ROOT` or `CHUCK_HOME`, use the same paths on every start.

An interactive install prints the verified Ubuntu dashboard address even with a
graphical desktop. Open that exact URL in your Windows browser. The default is
`http://127.0.0.1:4317/`. With `--no-start`, `--non-interactive` or a piped
installation, start it yourself using the commands below.

## Work in Ubuntu

Keep repositories and worktrees under `~/src`. For example, create that directory
with `mkdir -p ~/src` and add a project using `/home/alex/src/my-app`. Chuck uses
Linux paths for saved attachments too. A Windows path like `C:\work\my-app` typically
appears as `/mnt/c/work/my-app` in Ubuntu. Chuck never translates paths or moves your
files. Windows-mounted storage is outside the tested setup.

Install the provider CLI inside Ubuntu. **Settings → Backends** shows the resolved executable.
Sign in inside Ubuntu, for example with `"$HOME/.local/share/chuck/bin/chuck" auth codex`
or the same command with `auth claude`. Chuck skips Windows drive launchers on PATH.
Clear a Windows executable override or point it at the Linux installation. Chuck does
not import Windows credentials, settings or sessions.

## Restart and reconnect

Closing the browser leaves the dashboard and agents running while Ubuntu remains
active. Stopping the distribution or restarting Windows interrupts live work. Chuck
does not start at Windows sign-in. Return to the same distribution and user in
PowerShell, then run these commands in Ubuntu.

```bash
"$HOME/.local/share/chuck/bin/chuck" dashboard start --detach
"$HOME/.local/share/chuck/bin/chuck" dashboard open
```

The second command also works on its own to check a running dashboard and recover
its current address. Reopen that URL. Chuck reconciles interrupted sessions and
retains committed history. Check task ownership and the last recorded turn before
resuming. Restarting does not automatically resend your prompt. If Chuck cannot
verify a dashboard, follow [Recover a dashboard record](configuration.md#recover-a-dashboard-record).

### If Windows cannot reach the page

1. Check the distribution and user again. Run `dashboard open` in Ubuntu. If it
   fails there, check `~/.chuck/dashboard.log` before troubleshooting Windows.
2. A successful Ubuntu check only proves local readiness. In Windows, compare the
   exact port and expected project or session before entering anything. Another
   distribution or Windows program may be using that port. In PowerShell, check
   `Get-NetTCPConnection -State Listen -LocalPort 4317` with your actual port.
   Leave unfamiliar listeners alone.
3. If needed, at the next planned restart stop only your own dashboard after saving
   work. Pick a free port for this run, for example

   ```bash
   "$HOME/.local/share/chuck/bin/chuck" dashboard stop
   "$HOME/.local/share/chuck/bin/chuck" dashboard start --detach --port 4320
   ```

4. If localhost forwarding is disabled or unavailable, consult
   [Microsoft’s WSL networking guide](https://learn.microsoft.com/windows/wsl/networking)
   or your administrator. Keep the loopback listener and firewall intact. Phone
   pairing is separate.

## Update or roll back in Ubuntu

Use the same user and distribution. From v0.32.0 or earlier, first run the new release's
installer once. Older updaters refuse releases without bundled provider CLIs.

```bash
curl -fsSLo install.sh https://github.com/AsaphNoam/Chuck/releases/latest/download/install.sh
chmod u+x install.sh && ./install.sh
```

After that, or from v0.33.0 on, use the installed command. Check the current selection
before changing it. Choose update or rollback as needed.

```bash
"$HOME/.local/share/chuck/bin/chuck" update --check
"$HOME/.local/share/chuck/bin/chuck" update
```

To return to the previous release, use `"$HOME/.local/share/chuck/bin/chuck" update --rollback`.
Stop and restart the dashboard when ready to switch. If WSL stopped during an update,
check for pending recovery and follow the [update recovery instructions](operator-cli.md#first-upgrade-to-the-supporting-release-layout).
