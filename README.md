# Chuck

**Run a team of coding agents from one dashboard on your Mac or Ubuntu computer.**

Chuck launches and supervises Claude Code and Codex agents side by
side. You can watch every agent work, step in when one needs you, switch a live agent to another
model, and let agents hand work to each other. Everything runs locally: no account, no cloud
service, no telemetry.

![The Chuck dashboard with several agents working on one project](docs/images/dashboard.png)

## What you can do

Every agent gets a persistent name, a live status and a full streaming chat. No need to learn
Chuck first: ask Chucky, the built-in coordinator and guide, for an outcome and it proposes the agents and steps to get there.

![Chucky proposing a plan in chat](docs/images/chat.png)

**Run repeatable pipelines.** Define stages once (design, implement, review, ship) and start a run
with a goal. Chuck moves complex multi-step work between stages, with standing instructions and
orchestrators running the show. Define it once and reuse as much as you like.

![A completed pipeline run](docs/images/pipeline-run.png)

**Let agents argue it out.** A Think Tank puts several independent agents in one room to debate a
design. A judge then writes up the verdict.

![A Think Tank discussion ending in a verdict](docs/images/think-tank.png)

**Keep going when you hit a limit.** Switch a live agent from Claude to Codex, or to another model,
without losing its history.

![Switching an agent's backend after a quota error](docs/images/switch-model.png)

**You don't have to be the messenger anymore.** Select a sentence, an event or diff lines, attach an instruction and
send it to this agent or another one.

![Annotating a sentence and assigning it to the code reviewer](docs/images/annotate.png)

**Keep working on the go.** Pair a phone over your own Tailscale network to see what needs you,
approve permission requests and keep conversations going while you're away.

<img src="docs/images/phone-approve.png" alt="Approving a deploy permission request on a phone" width="320">

Chuck can also resume and search past sessions, give each parallel stream of work its own Git
worktree, run Claude Code in an embedded terminal, and be driven entirely from the
[`chuck` command line](docs/operator-cli.md).

## Install

Releases support **Apple-silicon Macs** and **Ubuntu 24.04 and 26.04 LTS** (desktop or server, x64
or ARM64), and include private copies of Claude Code and Codex. The same command installs the
right build for your computer, without administrator access. Sign in to the provider you choose.
You can select either a bundled copy or an existing local installation in **Settings → Backends**.

```sh
curl -fsSLo install.sh https://github.com/AsaphNoam/Chuck/releases/latest/download/install.sh
chmod u+x install.sh && ./install.sh
```

The installer checks the download against its published SHA-256 manifest. Run from a terminal as
above, it may offer to add Chuck to your `PATH` (zsh on macOS, Bash on Ubuntu), then opens the
dashboard for provider setup.
Use this installer once when upgrading from a release that requires bundled provider executables
to a release with a provider-free archive. After that upgrade, `chuck update` works as usual.
It never asks for credentials itself. Piping it instead (`curl … | bash`) installs
non-interactively: it prompts for nothing, starts nothing and prints the `dashboard start` command
to run next. For explicit sign-in or manual startup later:

```sh
chuck auth claude              # or: chuck auth codex
chuck dashboard start --detach # serves http://127.0.0.1:4317
chuck dashboard open
```

First-run setup walks you through choosing a backend and adding your first project.

### Ubuntu

The installer needs `curl`, which Ubuntu Desktop may not include (`sudo apt install curl`), and
`bash`, `tar`, `gzip`, `coreutils`, `findutils` and `util-linux`, which it does. Agents that work in Git
repositories need `git`, and `tmux` is optional. Chuck installs under `~/.local/share/chuck`.

On a server without a desktop, the installer prints the dashboard address instead of opening a
browser. The dashboard stays private to that computer, so forward its port over SSH from the
computer you are using, then open <http://127.0.0.1:4317> there:

```sh
ssh -N -L 127.0.0.1:4317:127.0.0.1:4317 you@your-server
```

On **Windows 11**, see [Ubuntu on WSL 2](docs/wsl.md) for setup, Windows browser access
and restart instructions. This requires Chuck v0.31.0 or later.
Windows walkthroughs are pending. Chuck has no native Windows installer.

> [!NOTE]
> Release builds are **not signed**, and the Mac build is not notarized. macOS may ask you to
> approve an unidentified developer the first time Chuck opens. Never bypass Gatekeeper or enter an administrator password
> for Chuck; the installer never asks for either. Checksums catch corrupted downloads, but without
> signing they can't prove a release is authentic.

Installer options: `--version X.Y.Z` picks a release, `--no-start` installs without opening the
dashboard, and `--non-interactive` is for scripts. On other Linux distributions,
or to hack on Chuck, see [building from source](docs/development.md).

## Update

```sh
chuck update --check
chuck update            # asks before downloading
chuck update --rollback # back to the previous Chuck release
```

By default Chuck runs **your installed** Claude Code and Codex. Updating those tools (for example
`claude update`) gives you new models at the next agent start, without a Chuck release. In
**Settings → Backends** you can instead pin a backend to the copy bundled with Chuck. `chuck update`
never touches your installed providers, and rollback restores only Chuck itself.

For the first upgrade from v0.29.0, run the new release's installer. After that, use the stable
`chuck update` command, including after a rollback. v0.31.0 upgrades the
database, and older versions cannot open it afterwards. If you roll back and Chuck reports a newer
database, use that command to return to a compatible release. See the
[upgrade and rollback instructions](docs/operator-cli.md#first-upgrade-to-the-supporting-release-layout).

## Safety and privacy

- The dashboard listens on `127.0.0.1` only. Configuration is plain JSON under `~/.chuck/`, and
  state is one local SQLite database.
- Phone access works only through your own Tailscale network, for phones you pair explicitly.
  Chuck is never exposed to the public internet.
- **New installs let agents run without permission prompts.** To change that, go to
  **Settings → Roles → Default permissions**, or set it per persona.

## Learn more

- [Configuration and files](docs/configuration.md): `~/.chuck` layout, roles, logs and
  environment variables
- [Operator CLI](docs/operator-cli.md): every command, with JSON output for scripting
- [Building from source](docs/development.md): prerequisites, dev setup, tests and the local
  HTTP API
- [Architecture overview](architecture-flow.md) and [repository map](MAP.md) for contributors

Chuck is an early project with a single maintainer. Bug reports are welcome: attach the last few
hundred lines of `~/.chuck/dashboard.log` ([how](docs/configuration.md#logs)).
