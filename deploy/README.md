# Deploying milepost

milepost runs as one process that owns the SQLite database. This guide runs it as a
launchd user agent, exposes it to your other devices with Tailscale Serve, and
connects Claude Code to it. The server can also run on Linux, see
[Server on a Linux VPS](#server-on-a-linux-vps).

## Install

```sh
make install
```

This builds the web UI and installs the binary at `~/.local/bin/milepost`,
independent of GOPATH. Add this directory to your shell's PATH if
needed:

```sh
export PATH="$HOME/.local/bin:$PATH"
```

Put that line in your shell configuration to keep it across sessions. To use a
different directory, pass the same absolute `INSTALL_DIR` to `make install`,
`make install-preview`, `make install-plists`, and later deploy commands:

```sh
make install INSTALL_DIR=/absolute/path/to/bin
make install-plists INSTALL_DIR=/absolute/path/to/bin
```

To update a running install, run `make deploy` on `main`. It refuses to run
on any other branch. It first checks that the migrations apply to a fresh
database (two migrations with one version only clash after both branches are
merged, and the server then fails to start), takes a database backup,
runs `make install` and restarts the launchd agent. Pending migrations are
applied when the new server starts. It also refuses when the configured server is
on another machine, see [Server on a Linux VPS](#server-on-a-linux-vps).

If the server is already down, the backup step fails because it goes through
the server. Recover with `make deploy-nobackup` on `main`: the same steps
without the backup (branch check, migration check, install, restart).

## Run at login with launchd

Generate the plists and load the server and backup agents:

```sh
mkdir -p ~/Library/LaunchAgents ~/Library/Logs
make install-plists
launchctl bootstrap gui/$(id -u) ~/Library/LaunchAgents/com.ksoichiro.milepost.plist
launchctl bootstrap gui/$(id -u) ~/Library/LaunchAgents/com.ksoichiro.milepost-backup.plist
```

To stop and unload the agents:

```sh
launchctl bootout gui/$(id -u) ~/Library/LaunchAgents/com.ksoichiro.milepost.plist
launchctl bootout gui/$(id -u) ~/Library/LaunchAgents/com.ksoichiro.milepost-backup.plist
```

Both plists run the command through `/bin/sh -c`. launchd expands neither `~`
nor `$HOME` in `ProgramArguments` or `StandardOutPath`, so the shell expands
`$HOME` and also handles the redirection into `~/Library/Logs/milepost.log`.
`make install-plists` embeds the selected installation directory in the four
plists of a server machine, replacing any existing files at those paths. Save any local plist
customizations before running it, then reapply them. Regenerate and reload the
agents when the directory changes.

The server plist has `RunAtLoad` and `KeepAlive`, so it starts at login and
restarts if it exits. Check it with `milepost server status` or read the log:

```sh
tail -f ~/Library/Logs/milepost.log
```

The label of the server agent is `com.ksoichiro.milepost`, and the other agents
add `-backup`, `-preview`, `-updater` and `-runner` (see
[Runner on another machine](#runner-on-another-machine)). To use another label, set
`LAUNCHD_LABEL` on every make call that needs it (for example
`make install-plists LAUNCHD_LABEL=org.example.mp`) and set `label` under
`[updater]` in the config file (or `MILEPOST_UPDATER_LABEL`) so the updater finds
its agents. A `*.plist` file is written as `<label><suffix>.plist`.

### Refine and `claude`

The launchd `PATH` does not include `~/.local/bin`, where Claude Code usually
lives. At startup the server looks for `claude` on `PATH`, then at
`~/.local/bin/claude` and `/opt/homebrew/bin/claude`. If yours is elsewhere,
set `claude_path` under `[refine]` in `~/.config/milepost/config.toml` (or
`MILEPOST_REFINE_CLAUDE_PATH`). A launchd user agent reads the Claude Code
subscription sign-in from the keychain without extra setup, so
`claude setup-token` is not needed. If Claude Code is not signed in, Refine
fails with a comment that says so.

Refine can also run with Codex. The server looks for `codex` the same way
(`codex_path` / `MILEPOST_REFINE_CODEX_PATH` to override) and uses the ChatGPT
sign-in that `codex login` stored in `~/.codex`. Each run picks its CLI: the
Refine button runs the default, set with `backend` under `[refine]` (or
`MILEPOST_REFINE_BACKEND`, `claude` unless changed), and its menu offers the other.
A project can choose the CLI for automatic refine in its settings. If only one
CLI is found, only that one can run.

Agent sessions and Ask can also run on Codex: pick the Codex backend in the
Start agent dialog, the Ask form, or the auto start setting. The host runs
`codex app-server` (the same `codex` binary, found as above) and turns its
events into the ones Claude Code produces, so the Agent tab looks the same.
Command and file change approvals appear in the Agent tab, and Stop
interrupts the running turn. Ask runs Codex in a read-only sandbox. The host
removes `OPENAI_API_KEY` and `CODEX_API_KEY` from Codex's environment, so
only the ChatGPT sign-in is used. Sessions run by Codex write as the actor
`codex`. The milepost plugin (MCP tools) is a Claude Code plugin and is not
loaded into Codex sessions.

## Nightly backup

`com.ksoichiro.milepost-backup.plist` runs `milepost data backup` every day at 03:30
through `StartCalendarInterval`. The server must be running because the CLI
asks it to write the backup. Output goes to the same log file.
Backups are pruned after every run, see "Backup retention" below.
For a nightly Markdown export as well, copy the backup plist under a new
label and replace `data backup` with
`data export --format markdown --out "$HOME/milepost-export"`
in its command string. Keep the full binary path and the log redirect, since
launchd does not include the installation directory on the PATH.

## HTTPS and remote access with Tailscale Serve

The server binds to `127.0.0.1:3832` and does not speak TLS. Let Tailscale
terminate TLS in front of it:

```sh
tailscale serve --bg 127.0.0.1:3832
```

The service is then reachable from your tailnet at
`https://<machine>.<tailnet>.ts.net`. The web UI is served from the same
port, so the same URL opens the app in a browser. Use `https://` exactly:
Serve does not answer plain `http://`, and the Tailscale IP with `:3832`
does not work because the server listens on localhost only. Point other
devices at it with
`MILEPOST_URL=https://<machine>.<tailnet>.ts.net` or `url` in
`~/.config/milepost/config.toml`.

## Previews

`milepost-preview` runs a separate milepost server per git worktree, each with its own
data, so you can try a branch next to production. A preview keeps its data
across `make preview` runs. Use `make preview PREVIEW_FLAGS=--reset` to wipe it
and seed it again. `make preview TASK=<task ID>` shows a milepost task ID next to
the preview name, and later runs keep it. One proxy routes `/<name>/` to the right server and
removes previews whose worktree was deleted, including one whose directory
was left behind without `.git`.

Install the binary and load the proxy plist:

```sh
make install-preview
make install-plists
launchctl bootstrap gui/$(id -u) ~/Library/LaunchAgents/com.ksoichiro.milepost-preview.plist
```

The plist follows the same `/bin/sh -c` pattern as the server plist and logs to
`~/Library/Logs/milepost-preview.log`. The proxy listens on `127.0.0.1:3833` and
sweeps once a minute. Unload it with `launchctl bootout` as shown above.

To update the proxy after a change to `milepost-preview` is merged, run
`make deploy-preview` on `main`. Like `make deploy` it refuses other
branches. It runs `make install-preview` and restarts the proxy's launchd
agent. Preview servers keep running across the restart.

Expose it over HTTPS on its own port so it does not collide with the server:

```sh
tailscale serve --bg --https=8443 http://127.0.0.1:3833
```

Tell `milepost-preview` the public origin so it prints working URLs:

```sh
mkdir -p ~/.local/share/milepost-preview
echo "https://<machine>.<tailnet>.ts.net:8443" > ~/.local/share/milepost-preview/origin
```

`MILEPOST_PREVIEW_ORIGIN` overrides the file. The proxy also uses the origin to
guard against DNS rebinding: it answers 403 unless the `Host` header is a
loopback address or the origin's host name. Without an origin, only loopback
works. Run `make preview` in a worktree to
start its preview, then open `https://<machine>.<tailnet>.ts.net:8443/`. That
page lists every preview, and `https://<machine>.<tailnet>.ts.net:8443/<name>/`
opens one of them.

The proxy and `make preview` must agree on the registry location, which follows
`XDG_DATA_HOME`. The launchd plist sets none, so leave `XDG_DATA_HOME` unset
when you run `make preview` too (the normal case). If you do set it, the proxy
will not see those previews.

## Optional bearer token

To require a token, give the server one. Clients send it as a bearer token. Set
the same value on the server and on every machine that runs the CLI. milepost looks
for it in this order and uses the first it finds:

1. The `MILEPOST_TOKEN` environment variable.
2. The file named by the `MILEPOST_TOKEN_FILE` environment variable. milepost sets
   it for agent sessions on a Remote Runner, there is no need to set it yourself.
3. `token_command` in `~/.config/milepost/config.toml`: a shell command (run with
   `/bin/sh -c`) whose output is the token, for a keychain or password manager.
4. A token file: `~/.config/milepost/token` (next to `config.toml`, following
   `XDG_CONFIG_HOME`), or the path in `token_file`. A relative `token_file` is
   relative to the config directory.
5. `token = "..."` in `config.toml`. Deprecated: it is still read, with a
   warning on every start and from `milepost config check`.

Keep the token out of `config.toml` itself. Agents are sometimes asked to read
that file, and a token in it ends up in the conversation. This keeps the token
from being shown by accident. It does not stop an agent running as the same
user from reading the token on purpose, wherever it is stored.

When `token_command` is set and fails or prints nothing, or `token_file` is set
and cannot be read, milepost stops with an error instead of trying the next source,
so the server never starts without authentication by mistake. An empty token
file is an error too. Only a missing default token file is skipped.

## Starting agents from milepost

The web UI can start an agent session on a task. This runs commands on the
Mac, so the server enables it only when it has a token. Without one the button
stays hidden and the API answers 403.

Create the token file as a real file, not a link into your dotfiles, and keep
it private:

```sh
mkdir -p ~/.config/milepost
[ -s ~/.config/milepost/token ] || openssl rand -hex 32 > ~/.config/milepost/token
chmod 600 ~/.config/milepost/token
```

The `-s` test keeps an existing token. milepost warns when the file is readable by
other users. After you set or change the token, each browser and installed web
app asks for it once.

To keep the token in the macOS keychain instead, store it once and point
`token_command` at it:

```sh
security add-generic-password -a "$USER" -s milepost -w "$(openssl rand -hex 32)"
```

```toml
token_command = "/usr/bin/security find-generic-password -s milepost -w"
```

Use absolute paths in `token_command`: launchd starts the server with a minimal
`PATH`. The command runs every time the server or a CLI command starts (up to
30 seconds), so a helper that asks to unlock (such as 1Password's `op read`)
asks on every CLI call. The token file avoids that.

If `config.toml` still has a `token` key from an earlier setup, move the value
into the token file and delete the line.

The same token serves the server, the CLI and `milepost mcp stdio`, so on this Mac
it lives in one place. Other machines that run the CLI need the same value (see
[Optional bearer token](#optional-bearer-token)).

## Agent sessions

Agent sessions (see the README) run `claude` on the Mac, so they need the
token from the section above. Without it the Start agent button stays hidden.
Three things must be in place on the Mac that runs the server:

- `claude` signed in, found as described in
  [Refine and `claude`](#refine-and-claude).
- `gh` signed in for the user that runs the server (`gh auth status`). It is
  needed only for Merge and finish. The server looks for it on `PATH`, then at
  `/opt/homebrew/bin/gh`. To use another binary set `gh_path` under
  `[github]` (or `MILEPOST_GH_PATH`).
- The worktree root readable in the Claude Code sandbox. Agents work in
  `~/.milepost/worktrees/<prefix>/<name>`, outside the repository. If your Claude
  Code settings restrict reads (a sandbox read allowlist), add
  `~/.milepost/worktrees`, or the directory you set as `worktree_dir`.

The server starts each session as a separate `milepost agent host` process in its
own process group, so sessions survive `make restart`. The host and `gh` run
with the environment of your login shell (`$SHELL -l`), because launchd's
`PATH` lacks `go`, `pnpm`, `mise` and the `gh` keychain token. Keep the tools
agents need available in that shell's startup files. The git commands milepost runs
itself (Create repository, worktrees, the README commit of an empty repository,
local merges and their checks) use the same environment, so the commits milepost
makes are signed when your git config says so and `gpg` is on that shell's
`PATH`. When the login shell cannot be read, the server logs a warning and runs
`gh` and git with its own environment. The host removes
`ANTHROPIC_API_KEY`, `ANTHROPIC_AUTH_TOKEN` and `ANTHROPIC_BASE_URL` from that
environment, so agents always use the claude.ai sign-in and never bill the API
beyond the subscription.

```toml
[agent]
idle_timeout = "12h"
log_retention = "168h"
worktree_dir = "~/.milepost/worktrees"

[github]
gh_path = "/opt/homebrew/bin/gh"
```

If `claude` or `git` cannot be found, the server logs `agent sessions are
unavailable` at startup and the web UI shows the reason. A missing `gh` only
disables merging.

### Push notifications

Web Push works over the Tailscale HTTPS URL (or `localhost`) once the service
worker is installed. Each browser turns it on with "Notify when an agent needs
you or a refine finishes" in Preferences. The server needs no setup beyond an optional contact for
the push services:

```toml
[push]
subject = "mailto:you@example.com"   # or MILEPOST_PUSH_SUBJECT, default mailto:milepost@localhost
```

## Runner on another machine

A runner is another machine of yours that runs Refine, Ask and agent sessions for
this server. What it does and how a project uses it is in the
[configuration reference](../docs/configuration.md#runners-on-other-machines).
This section sets one up on a Mac or on Linux and keeps it running. Read "Runners on other
machines" in [SECURITY.md](../SECURITY.md) first: whoever controls the server can
run commands on the runner.

On the server:

- It has a token ([Optional bearer token](#optional-bearer-token)).
- The runner reaches it over `https`
  ([Tailscale Serve](#https-and-remote-access-with-tailscale-serve)).
- It needs neither `claude`, `codex`, `gh`, `git` nor the repositories for the
  projects that list a runner.

On the runner machine:

1. Install `git`, `gh` and `claude` or `codex`, sign in to them, and clone the
   repositories.
2. Build and install milepost with `make install` from a clean checkout of `main`.
   The commit does not have to be the server's: the runner moves to the server's
   version by itself (see [Update](#update-a-runner)). It does not need the server
   token, so do not copy it there.
3. In the web UI open Preferences, "Runners", press "Add runner" and run the
   register command it shows. It asks for the code:

   ```sh
   milepost runner register --url https://<machine>.<tailnet>.ts.net
   ```

4. Keep it running. On Linux, follow [Run it with systemd](#run-it-with-systemd)
   instead. On a Mac, load the launchd agent:

   ```sh
   mkdir -p ~/Library/LaunchAgents ~/Library/Logs
   make install-runner-plist
   launchctl bootstrap gui/$(id -u) ~/Library/LaunchAgents/com.ksoichiro.milepost-runner.plist
   ```

5. The runner shows "Online" in Preferences. Choose it in the Settings of a
   project, with the path of the clone on that machine.

Use `make install-runner-plist` and not `make install-plists` on a machine that is
only a runner. launchd loads every file in `~/Library/LaunchAgents` at login, so
the server's plists would start a second server there.

The agent starts at login and again when it exits. It writes to
`~/Library/Logs/milepost-runner.log`. The tools are found through your login shell,
as described in [Agent sessions](#agent-sessions). While the Mac sleeps the runner
is offline and its work waits. milepost does not keep the Mac awake.

### Run it with systemd

On a Linux machine with systemd the runner is a user service. Run these commands as
the user that registered the runner, without `sudo` except where it is shown, in the
checkout you installed from:

```sh
mkdir -p ~/.config/systemd/user
cp deploy/systemd/milepost-runner.service ~/.config/systemd/user/
sudo loginctl enable-linger "$USER"
systemctl --user daemon-reload
systemctl --user enable --now milepost-runner
```

Lingering starts the service at boot and keeps it running after you log out. Without
it, logging out also ends the agent sessions.

The unit starts `~/.local/bin/milepost`. If you installed to another `INSTALL_DIR`, run
`systemctl --user edit milepost-runner` before the last command and set the path. The
empty line removes the first value:

```ini
[Service]
ExecStart=
ExecStart=/absolute/path/to/bin/milepost runner run
```

If `systemctl --user` says that it cannot connect to the bus, which happens after
`sudo -iu` or `su`, run `export XDG_RUNTIME_DIR=/run/user/$(id -u)` first.

Look after it with:

```sh
systemctl --user status milepost-runner      # is it running
journalctl --user -u milepost-runner -f      # log of the runner
systemctl --user restart milepost-runner     # restart it, agent sessions go on
systemctl --user stop milepost-runner        # stop it until the next boot
```

- The service starts again whenever it exits, also after an update. A stop or a
  restart ends only the runner. The log then names the processes of the agent
  sessions as left over, which is intended. A reboot ends them.
- The tools are found through your login shell, which runs without a terminal
  (`$SHELL -l -c`). Many distributions leave `~/.bashrc` early in that case, so set
  `PATH` in `~/.profile` (or `~/.bash_profile` if you have one). Restart the service
  after a change. `milepost runner list` on a machine with the CLI shows what was found.

### Update a runner

A runner follows the version of the server, newer or older. After the server was
updated it downloads the signed build of the same commit, checks it, lets its
running jobs end, replaces its binary and exits, and launchd or systemd starts the new
one. Agent sessions go on, because each has a process of its own. A machine that was off
or asleep does this when it is back. Preferences, "Runners" shows where each one is.

When the new version does not start, or the server refuses it, the runner puts the
previous binary back and goes on with it. The row then says why, and the runner does
not try that commit again until you press "Retry" or the server gets another version.

- `milepost runner run` started directly in a terminal does not come back after an
  update. It exits, and the next start runs the new version. The restart is the work
  of launchd or systemd, which starts the runner again whenever it exits.
- A runner can only follow on a platform that has [signed builds](#signed-builds). On
  another one, update it by hand.
- A runner does not update when it is a local build (changed files, or a build
  without a commit), when its user cannot write to the folder of the binary, when
  `auto_update = false` is set under `[runner]` in its `config.toml`, or when the
  server is a local build itself. The row names the reason.
- The first version that can do this has to be installed by hand once on each runner.

To update a runner by hand, pull, run `make install` and restart the agent:

```sh
launchctl kickstart -k gui/$(id -u)/com.ksoichiro.milepost-runner   # Mac
systemctl --user restart milepost-runner                            # Linux
```

### Stop using a runner

To stop using the machine, press "Revoke" in Preferences and unload the agent.
Without the second step launchd or systemd keeps starting a runner that the server refuses:

```sh
launchctl bootout gui/$(id -u)/com.ksoichiro.milepost-runner
rm ~/Library/LaunchAgents/com.ksoichiro.milepost-runner.plist
```

On Linux the second step is:

```sh
systemctl --user disable --now milepost-runner
rm ~/.config/systemd/user/milepost-runner.service
systemctl --user daemon-reload
```

If no other service of this user needs it, turn lingering off with
`sudo loginctl disable-linger "$USER"`.

## Server on a Linux VPS

The server also runs on a small Linux machine that is always on, with
[runners](#runner-on-another-machine) for Refine, Ask and agent sessions. It runs as
a systemd user service. The binary is built on your Mac and copied over ssh, so
the VPS needs no Go, Node or checkout, and 1 GB of memory is enough.

You need a VPS on x86_64 or aarch64 with systemd that you reach with `ssh`, and
Tailscale on it. Below, `my-vps` is the name `ssh` knows it by. Run the `make`
commands in the main checkout on the Mac, on `main`.

One user can log in and run the server, but two are safer:
[Secure the VPS](#secure-the-vps) separates them. In this document `milepost` is then the
server user. With two users every `make` command for the VPS also needs
`VPS_RUN_AS=milepost`. With one, leave out `sudo -iu milepost` where a command has it.

### Prepare the VPS

Log in as the user that will run the server. It does not have to be root. Your
time zone may differ:

```sh
sudo apt-get install -y tzdata
sudo timedatectl set-timezone Asia/Tokyo
sudo loginctl enable-linger "$USER"
```

The nightly backup and the dates the server works with (due dates, schedules) use
the time zone of the host. `tzdata` has the zones that schedules name. Lingering
starts your services at boot and keeps them running after you log out.

Give the server a token, readable only by this user. Runners and access from
other machines need one:

```sh
mkdir -p ~/.config/milepost
chmod 700 ~/.config/milepost
(umask 077 && openssl rand -hex 32 > ~/.config/milepost/token)
```

When you move an existing server, use its token here, so that browsers and other
clients stay signed in.

`~/.config/milepost/config.toml` is optional, see the
[configuration reference](../docs/configuration.md). Two things are different from a
Mac:

- `[updater]` with `enabled = true` turns on "Server update" in the web UI, which
  updates this server without a Mac. See [Remote update](#remote-update).
- Leave `url` out, or keep it at `http://127.0.0.1:3832`. The backup, the update and
  the restore ask the server through it.

### Secure the VPS

Whoever gets into the VPS controls the server, and through it every runner. This
section closes what milepost does not need:

- SSH only from your tailnet, on another port, with a key and for one user.
- Two users, so that the server and the agents on the VPS cannot become root:

  | User | SSH | `sudo` | Password |
  | --- | --- | --- | --- |
  | login user | yes, with a key only | yes, with the password | strong, used nowhere else, in your password manager |
  | server user | no | no | locked |

- A firewall, and automatic security updates with a reboot at night.

Do it once, after [Prepare the VPS](#prepare-the-vps) or later on a VPS that has been
running for a while. The user that runs the server now stays the server user, and the
login user is new, so no data moves. If that user is root, start with
[When root runs the server](#when-root-runs-the-server). The commands are for
Debian 13 and work on Ubuntu with the difference named in step 3.

The server user can still read the server token, and so can an agent that runs on the
VPS ([`SECURITY.md`](../SECURITY.md)). The two users protect root, not the token.

**Before you start:**

- Log in through the console of the provider. It is the only way in when SSH or
  Tailscale does not work. Do not go on until this works.
- In the admin console of Tailscale, turn off key expiry for the VPS. Otherwise it leaves
  the tailnet after some months, and SSH with it. The Mac must be in the tailnet too.
- Back up: `systemctl --user start milepost-backup`, and a snapshot at the provider if it
  has them.
- Write down how it is now, in case you have to go back:

  ```sh
  cat /etc/os-release; id; systemctl --user status milepost --no-pager
  sudo sshd -T; sudo ss -tulpn; sudo ufw status verbose; sudo nft list ruleset
  ```

Keep this session open until step 7. Set these names in every shell on the VPS in which
you run the commands below. Use a port of your own between 1024 and 32767:

```sh
LOGIN_USER=alice
SERVER_USER=milepost   # the user that runs the server now
SSH_PORT=2222
```

**1. Create the login user.** `adduser` asks for the password. The second part gives it
the keys that you use now:

```sh
sudo adduser "$LOGIN_USER"
sudo usermod -aG sudo "$LOGIN_USER"
sudo install -d -m 700 -o "$LOGIN_USER" -g "$LOGIN_USER" "/home/$LOGIN_USER/.ssh"
sudo install -m 600 -o "$LOGIN_USER" -g "$LOGIN_USER" ~/.ssh/authorized_keys \
  "/home/$LOGIN_USER/.ssh/authorized_keys"
sudo nano "/home/$LOGIN_USER/.ssh/authorized_keys"   # delete the keys you do not need
```

**2. Let it switch to the server user**, without a password and to this user only. The
`make` commands need this. The last line lets `systemctl --user` work after the switch:

```sh
echo "$LOGIN_USER ALL=($SERVER_USER) NOPASSWD: ALL" | sudo tee /etc/sudoers.d/90-milepost
sudo chmod 440 /etc/sudoers.d/90-milepost
sudo visudo -c
echo 'export XDG_RUNTIME_DIR=/run/user/$(id -u)' | sudo tee -a "/home/$SERVER_USER/.profile"
```

**3. Turn on the firewall and open the new port next to the old one.** The firewall
refuses what comes in, except SSH. Port 22 stays open until step 5:

```sh
sudo apt-get install -y ufw
sudo ufw default deny incoming
sudo ufw default allow outgoing
sudo ufw allow 22/tcp
sudo ufw allow in on tailscale0 to any port "$SSH_PORT" proto tcp
sudo ufw enable
printf 'Port 22\nPort %s\n' "$SSH_PORT" | sudo tee /etc/ssh/sshd_config.d/00-milepost.conf
sudo sshd -t && sudo systemctl restart ssh
sudo ss -tlpn | grep ssh
```

The last command must show both ports. On Ubuntu, systemd opens the ports: run
`sudo systemctl daemon-reload && sudo systemctl restart ssh.socket` too.

Turn off Tailscale SSH and the right of other users to change Tailscale. Both would be a
way around these settings:

```sh
sudo tailscale set --ssh=false --operator=
```

**4. Try the new way in.** Put this into `~/.ssh/config` on the Mac, with the name of the
VPS in the tailnet. The name `my-vps` stays, so nothing changes for the `make` commands:

```
Host my-vps
  HostName my-vps.my-tailnet.ts.net
  Port 2222
  User alice
```

In a second terminal on the Mac, each of these must work. The first asks for the password
of the login user, the others for none:

```sh
ssh -t my-vps sudo true
ssh my-vps sudo -n -u milepost true
ssh my-vps sudo -iu milepost systemctl --user is-active milepost
```

If you have not installed milepost yet, leave out the last one.

**5. Close the old way in.** Only after step 4 worked. Log in with `ssh my-vps`, set the
three names again and run:

```sh
sudo tee /etc/ssh/sshd_config.d/00-milepost.conf <<END
Port $SSH_PORT
PubkeyAuthentication yes
PasswordAuthentication no
KbdInteractiveAuthentication no
PermitRootLogin no
AllowUsers $LOGIN_USER
END
sudo sshd -t && sudo systemctl restart ssh
sudo ufw delete allow 22/tcp
sudo sshd -T | grep -E '^(port|pubkeyauth|passwordauth|kbdinter|permitroot|allowusers)'
```

The last command shows what is in force. It must show one port, one user and the values
above. Another file that also sets `Port` or `AllowUsers` adds to them: find it with
`grep -rE '^\s*(Port|AllowUsers)' /etc/ssh` and remove the line there. On Ubuntu restart
`ssh.socket` again as in step 3. If the provider has a firewall of its own, let it refuse
all incoming connections too.

Check in another terminal that `ssh my-vps` still works before you go on.

**6. Take the rights from the server user.** First look where it has them. Images of
providers often allow `sudo` without a password in a file of their own, such as
`90-cloud-init-users`:

```sh
id "$SERVER_USER"
sudo grep -rnE "NOPASSWD|$SERVER_USER" /etc/sudoers /etc/sudoers.d
```

Delete the file or line that gives rights to the server user, but not `90-milepost`. Take
the user out of every group that is as good as root: `sudo`, `adm`, `docker`, `lxd` and
`disk`, as far as `id` shows them. Then lock the password and remove the keys:

```sh
sudo rm /etc/sudoers.d/90-cloud-init-users   # if it is the one
sudo deluser "$SERVER_USER" sudo             # once per group
sudo passwd -l "$SERVER_USER"
sudo rm -f "/home/$SERVER_USER/.ssh/authorized_keys" /root/.ssh/authorized_keys
sudo visudo -c
sudo -l -U "$SERVER_USER"
```

The last command must say that the user is not allowed to run sudo. Do not use
`usermod --expiredate` or `chage -E` to lock it, because its services would not start any
more.

Only the server user may read its files:

```sh
sudo chmod 700 "/home/$SERVER_USER" "/home/$SERVER_USER/.config/milepost"
sudo find "/home/$SERVER_USER/.config/milepost" -type f -exec chmod 600 {} +
```

Then look for other users and services that you do not need. The first command lists
the users who can have a password or a shell, the second what listens for connections:

```sh
awk -F: '$3 == 0 || ($3 >= 1000 && $3 < 65534)' /etc/passwd
sudo ss -tulpn
```

Remove such a user with `sudo deluser NAME`, and stop such a service with
`sudo systemctl disable --now NAME`. `sshd`, `tailscaled`, `milepost` on 127.0.0.1, and
the DNS, DHCP and time services of the system belong there.

**7. Install security updates by themselves.** When one needs a reboot, the VPS restarts
at 04:30, and milepost is away for a minute. This is an hour after the nightly backup, so
choose another time if your backup takes longer:

```sh
sudo apt-get install -y unattended-upgrades
sudo tee /etc/apt/apt.conf.d/20auto-upgrades <<'END'
APT::Periodic::Update-Package-Lists "1";
APT::Periodic::Unattended-Upgrade "1";
END
sudo tee /etc/apt/apt.conf.d/52milepost <<'END'
Unattended-Upgrade::Automatic-Reboot "true";
Unattended-Upgrade::Automatic-Reboot-Time "04:30";
END
sudo unattended-upgrade --dry-run --debug | tail
sudo tailscale set --auto-update
```

This covers the packages of the distribution. Tailscale updates itself with the last
line. Litestream from the off-site backup stays as it is until you install a newer one.

Then restart with `sudo reboot` and check, from the Mac:

| Check | Expected |
| --- | --- |
| `ssh my-vps` | works |
| `ssh -p 22 my-vps` | fails |
| `ssh milepost@my-vps`, `ssh root@my-vps` | `Permission denied (publickey)` |
| `ssh -o PubkeyAuthentication=no my-vps` | `Permission denied (publickey)` |
| `nc -vz -w 5 <public address> 2222`, and the same with 22 | fails |
| `ssh my-vps sudo -iu milepost sudo -n true` | fails |
| `ssh my-vps sudo -iu milepost systemctl --user is-active milepost milepost-backup.timer milepost-updater.path` | `active` three times |
| the same with `milepost-litestream milepost-offsite.timer`, if you have the off-site backup | `active` twice |
| the web UI and the runners in Preferences | as before |

#### Work with two users

From now on:

- The `make` commands need the server user. Put it into the profile of your shell on the
  Mac, or at the end of each command:

  ```sh
  export VPS_RUN_AS=milepost
  make deploy-vps VPS=my-vps
  ```

  This goes for all of them: `install-vps`, `install-vps-units`, `install-vps-offsite`,
  `deploy-vps`, `deploy-vps-nobackup`, `rollback-vps`, `rollback-vps-db` and
  `load-test-vps`. They log in as the login user and switch. When you forget the name,
  they stop before they change anything.
- For the commands "on the VPS" in this document, open a shell of the server user with
  `ssh -t my-vps sudo -iu milepost`. Those that begin with `sudo` are for the login user.

#### When you are locked out

Log in on the console of the provider as the login user, with its password.

- **Tailscale does not work.** See `tailscale status` and
  `journalctl -u tailscaled -n 50`. To get in over the internet meanwhile, run
  `sudo ufw allow 2222/tcp`, open the port at the provider and connect to the public
  address. The key is still needed. Undo it with `sudo ufw delete allow 2222/tcp`.
- **SSH refuses you.** `journalctl -u ssh -n 50` says why. `sudo sshd -t` checks the
  files, and `sudo sshd -T` shows what is in force. Correct
  `/etc/ssh/sshd_config.d/00-milepost.conf` and run `sudo systemctl restart ssh`.
- **The password is lost.** Use the rescue mode of the provider, or restore the
  [off-site backup](#recover-from-the-off-site-backup) on a new VPS.

After you restored a snapshot or an image of the provider, check step 6 again. The
setup of a new machine can give the first user its rights back.

#### When root runs the server

Move it to a user of its own first. Everything here runs as root on the VPS, except the
`make` command. Back up before you start, and leave out the units you do not have:

```sh
systemctl --user disable --now milepost-offsite.timer milepost-backup.timer \
  milepost-updater.path milepost-updater.service milepost milepost-litestream
loginctl disable-linger root
adduser --disabled-password --comment "" milepost
loginctl enable-linger milepost
install -d -m 700 -o milepost -g milepost /home/milepost/.config \
  /home/milepost/.local /home/milepost/.local/share
cp -a /root/.config/milepost /home/milepost/.config/
cp -a /root/.local/share/milepost /home/milepost/.local/share/
chown -R milepost:milepost /home/milepost/.config /home/milepost/.local
grep -rn /root /home/milepost/.config/milepost   # correct these paths
```

Do steps 1 and 2 above, with `SERVER_USER=milepost`. Run
`make install-vps VPS=my-vps VPS_RUN_AS=milepost` on the Mac with `User alice` in
`~/.ssh/config`, and `make install-vps-offsite` if you had the off-site backup. When the
web UI works, go on with step 3. Delete `/root/.local/share/milepost` and
`/root/.config/milepost` at the end.

### Install

```sh
make install-vps VPS=my-vps
```

This builds the binary, copies it to `~/.local/bin/milepost` and the units in
`deploy/systemd` to `~/.config/systemd/user`, enables the server, the backup timer and
the updater, and ends when the server answers. Then publish it in your tailnet, on the
VPS:

```sh
sudo tailscale serve --bg 127.0.0.1:3832
```

The server is now at `https://<machine>.<tailnet>.ts.net`, see
[HTTPS and remote access](#https-and-remote-access-with-tailscale-serve). It
listens on localhost only, so no port has to be open to the internet. Set this
address as `url` in the `config.toml` of the machines that use the server.

### Look after it

On the VPS:

```sh
systemctl --user status milepost             # is it running
journalctl --user -u milepost -f             # log of the server
journalctl --user -u milepost-backup         # log of the nightly backup
journalctl --user -u milepost-updater        # log of the updates from the web UI
systemctl --user list-timers                 # when the next backup runs
systemctl --user start milepost-backup       # back up now
```

The server starts at boot and again after a crash. The backup runs every day at
03:30, or at the next boot when the machine was off then. Backups go to
`~/.local/share/milepost/backups` and are pruned as described in
[Backup retention](#backup-retention). They are on the same disk as the database and
leave out the images. The [off-site backup](#off-site-backup) covers both.

Change a unit with `systemctl --user edit milepost`, not in the file itself. After
the files in `deploy/systemd` changed, `make install-vps-units VPS=my-vps` replaces
the ones on the VPS. An update does not do that. "Server update" in the web UI says
when it is needed.

### Update

Two ways lead to the same result: "Server update" in the web UI
([Remote update](#remote-update)), and this command on the Mac:

```sh
make deploy-vps VPS=my-vps
```

The command builds `main` itself, so it also works for a commit that CI has not
published. Only one update runs at a time. The command stops before it changes anything
when one from the web UI is running.

While the old server keeps running, it checks that you are on `main`, that the
migrations apply to a fresh database and that the new binary accepts the
`config.toml` on the VPS. Then it takes a backup, stops the server, swaps the binary
and starts it. It ends with `updated from A to B` once the server answers with the
new version.

If that does not happen within 60 seconds, or the new server stops while it starts, it
puts the previous binary and the backup back, starts the old version and fails. The time
the server spends on migrations does not count: with a large database they can take
minutes, and the command says `the database is being migrated` while it waits. What was written in the few seconds
between the backup and the stop is lost in that case.

If the server is down, the backup cannot be taken. `make deploy-vps-nobackup` does the
same without it. A failed update then puts back only the binary.

Afterwards, whichever way you used, the runners follow by themselves
([Update a runner](#update-a-runner)). One that does not update keeps working as long
as its protocol is at most one behind the server's, and only new features may be
missing. Further behind, it gets no more jobs until you update it.

`make deploy` is for a server on the same Mac. When `url` (or `MILEPOST_URL`) points to
another machine, it stops before it changes anything, and so does
`make deploy-nobackup`. To deploy on the Mac all the same, put
`MILEPOST_URL=http://127.0.0.1:3832` in front.

### Go back to the previous version

An update keeps the previous binary as `~/.local/bin/milepost.prev` and the database
from before it as `~/.local/state/milepost/pre-update.db`. Only the last update can be
undone.

| Command | Binary | Database |
| --- | --- | --- |
| `make rollback-vps VPS=my-vps` | previous | stays, nothing is lost |
| `make rollback-vps-db VPS=my-vps` | previous | from before the update, **everything written since then is lost** |

Use the second one only when the update brought migrations that the previous
version cannot work with. This lists them, with the two versions that `deploy-vps`
printed:

```sh
git diff --name-only A B -- internal/store/migrations
```

If it prints nothing, `make rollback-vps` is enough. The replaced database stays on the
VPS as `~/.local/share/milepost/milepost.db.replaced-<time>` for 30 days.

### Off-site backup

This keeps a copy of the database and the images in a bucket at an S3-compatible
provider. [Litestream](https://litestream.io) copies the database half a minute after a
change and keeps 7 days of it. [rclone](https://rclone.org) copies new images once an
hour. The same hourly run checks that the copy of the database is complete. It reports
a failure as a milepost notification and through a monitoring service, which also
notices when the VPS is down or the timer never ran.

Encryption at rest is up to the provider. `config.toml`, the token and the key of the
bucket are not in the copy. Keep them in a password manager.

**Prepare**, once:

1. Create a private bucket, and a key that can read, write and delete in this bucket
   only. Plan for about 5 times the size of the database plus the images: a database
   of about 1 GB made a daily snapshot of 0.7 GB, and 7 days of them are kept.
2. Create a check at a monitoring service with the URL format of
   [healthchecks.io](https://healthchecks.io), with a period of 1 hour and a grace time
   of 2 hours.
3. On the VPS, install the tools. This is for x86_64. For aarch64 the file is
   `litestream-0.5.21-linux-arm64.deb` with the checksum
   `4cba95357dfc752e85cc2a1346246553aa8a9c23031e9cf6b5ba0fd610fd6a4f`:

   ```sh
   sudo apt-get install -y rclone curl
   curl -fLO https://github.com/benbjohnson/litestream/releases/download/v0.5.21/litestream-0.5.21-linux-x86_64.deb
   echo "af7f16bf7d5783e464c4d52375c46081ad0b91dd69430f2defeae30fb96c26fd  litestream-0.5.21-linux-x86_64.deb" | sha256sum -c
   sudo apt-get install -y ./litestream-0.5.21-linux-x86_64.deb
   ```

   Do not enable the `litestream` system service of the package. milepost brings its
   own unit.
4. On the VPS, write `~/.config/milepost/offsite.toml` and run
   `chmod 600 ~/.config/milepost/offsite.toml`:

   ```toml
   endpoint = "https://s3.example.com"
   region = "auto"          # what the provider says, "auto" at Cloudflare R2
   bucket = "my-bucket"
   prefix = "milepost-1"    # a directory in the bucket
   access_key_id = "..."
   secret_access_key = "..."
   ping_url = "https://hc-ping.com/..."    # optional
   # data_dir = "..."       # only when the server does not use the default
   ```

**Start it** from the Mac:

```sh
make install-vps-offsite VPS=my-vps
```

It copies the script and the units, makes the first copy and ends with
`the off-site backup is up to date`. Run it again after `scripts/offsite.py` or its
units changed. An update of the server does not replace them.

Then run `milepost push send "Test"` on the VPS. The browsers with notifications on
show it. When there are none, the command says so.

**Look after it** on the VPS:

```sh
journalctl --user -u milepost-offsite        # the hourly runs, and why one failed
journalctl --user -u milepost-litestream     # the copy of the database
~/.local/bin/milepost-offsite run            # check now
```

You get one notification per failure, not one an hour. After the cause is fixed the
next run succeeds by itself.

**Test a restore** every few months. It reads the storage only and leaves the server
alone:

```sh
~/.local/bin/milepost-offsite restore ~/restore-test
rm -r ~/restore-test
```

It checks the database and prints the number of rows and images, the number of images
that are missing, and the time it took. Images can be up to an hour behind the
database. It works on any machine with `litestream`, `rclone`, `offsite.toml` and Python
3.11 or later, as `python3 scripts/offsite.py restore DIR`. The `python3` that comes with
macOS is too old.

### Recover from the off-site backup

On a new VPS, restore before you start the off-site backup there:

1. [Prepare the VPS](#prepare-the-vps), [secure it](#secure-the-vps) and
   [install](#install) milepost, with the token from your password manager.
2. Install the two tools and write `offsite.toml` as above, with the same `prefix`.
3. From the Mac, copy the script:

   ```sh
   ssh my-vps 'sudo -iu milepost sh -c "cat > .local/bin/milepost-offsite && chmod 755 .local/bin/milepost-offsite"' \
     < scripts/offsite.py
   ```

4. On the VPS, replace the empty data directory:

   ```sh
   systemctl --user stop milepost
   mv ~/.local/share/milepost ~/.local/share/milepost.empty
   ~/.local/bin/milepost-offsite restore ~/.local/share/milepost
   systemctl --user start milepost
   ```

5. From the Mac: `make install-vps-offsite VPS=my-vps`. It continues the same copy. When
   you forget step 4, it refuses, because an empty database would become the newest copy.

On a VPS with 1 GB of memory and the storage on the same machine, restoring a database of
about 1 GB and several hundred images took between 17 and 46 seconds. Over a network the
download comes on top.

### Move the server to the VPS

You copy the database file and the images while no server runs. Nothing is exported, so
settings, runners, push subscriptions and the history of the tasks come along. Worktrees
and agent processes do not.

**Before the day of the move:**

1. Set up the VPS up to [Install](#install), with the token of the Mac. Run
   `make deploy-vps VPS=my-vps` and `make deploy` from the same commit.
2. The VPS has no repositories. Every project whose Refine, Ask or agent sessions you
   use needs a runner in its Settings, with the path of the clone on that runner. The
   Mac can be that runner ([Runner on another machine](#runner-on-another-machine)).
3. Copy the settings you need from the `config.toml` of the Mac, without `url`
   and the paths of the Mac. If remote clients use `/mcp`, set
   `mcp_remote`, and `mcp_oauth_origin` with the new address.
4. Do the "Prepare" steps of the [off-site backup](#off-site-backup). If you tried it with
   test data, stop `milepost-offsite.timer` and `milepost-litestream` on the VPS and set a
   new `prefix`.

**The move:**

1. Finish or stop the agent sessions. Open the web UI on each device that was offline, so
   that it sends its waiting changes.
2. On the Mac, stop the server and its jobs, and keep them from starting at the next
   login. A job that you did not install gives an error that you can ignore:

   ```sh
   for job in milepost milepost-backup milepost-updater; do
     launchctl disable gui/$(id -u)/com.ksoichiro.$job
     launchctl bootout gui/$(id -u)/com.ksoichiro.$job
   done
   ```

3. On the VPS, move the test data aside:

   ```sh
   systemctl --user stop milepost milepost-backup.timer
   mv ~/.local/share/milepost ~/.local/share/milepost.test
   mkdir -m 700 ~/.local/share/milepost
   ```

4. On the Mac, copy the data. Leave out a name that does not exist, and add
   `milepost.db-wal` if that file is there. `agents`, `refine-logs`, `help-chat` and
   `ask-chat` hold the history of old sessions and chats. Add them if you want to read it
   later:

   ```sh
   COPYFILE_DISABLE=1 tar --no-xattrs -C ~/.local/share/milepost -cf - \
     milepost.db task-images agent-images agent-images-pending |
     ssh my-vps 'sudo -iu milepost tar -C .local/share/milepost -xf -'
   ```

5. Compare the two sides from the main checkout. `diff` prints nothing when they are
   equal:

   ```sh
   ssh my-vps 'sudo -iu milepost sh -c "cat > .local/bin/milepost-offsite && chmod 755 .local/bin/milepost-offsite"' \
     < scripts/offsite.py
   python3.13 scripts/offsite.py summary ~/.local/share/milepost > mac.txt
   ssh my-vps 'sudo -iu milepost .local/bin/milepost-offsite summary .local/share/milepost' > vps.txt
   diff mac.txt vps.txt
   ```

6. On the VPS: `systemctl --user start milepost milepost-backup.timer`. Look at a few
   tasks and images at the new address.
7. From the Mac: `make install-vps-offsite VPS=my-vps`.

**Then change the clients** to the new address:

- `url` in the `config.toml` of each machine with the CLI or the plugin, and the address
  in the browser extension. Restart open agent sessions.
- Runners: press "Add runner", run `milepost runner register --url` with the new address
  and restart the agent of the runner.
- Browsers and phones: open the new address, sign in, install the app again and turn
  notifications on. Remove the old app, which goes on showing the old address.
- Remote MCP clients with OAuth: connect them again.

Do not start the server on the Mac any more. What is written there is not on the VPS.
Its data directory stays as it was, as a last copy.

### Move back to the Mac

The same in the other direction, with everything that was written on the VPS:

1. Finish or stop the agent sessions. On the VPS, stop the server first and Litestream
   last, so that it uploads the last changes:

   ```sh
   systemctl --user disable --now milepost-offsite.timer milepost-backup.timer milepost
   systemctl --user disable --now milepost-litestream
   ls -A ~/.local/share/milepost
   ```

2. On the Mac, keep the old data and copy the new. Add `milepost.db-wal` if the VPS has
   that file, or the last changes are missing. Leave `.milepost.db-litestream` there:

   ```sh
   mv ~/.local/share/milepost ~/.local/share/milepost.before-vps
   mkdir -m 700 ~/.local/share/milepost
   ssh my-vps 'sudo -iu milepost tar -C .local/share/milepost -cf - \
     milepost.db task-images agent-images agent-images-pending' |
     tar -C ~/.local/share/milepost -xf -
   ```

3. Compare the two sides as in the move above.
4. Install the version of the VPS, or a newer one, on the Mac with `make install` and
   start the server:

   ```sh
   for job in milepost milepost-backup milepost-updater; do
     launchctl enable gui/$(id -u)/com.ksoichiro.$job
     launchctl bootstrap gui/$(id -u) ~/Library/LaunchAgents/com.ksoichiro.$job.plist
   done
   ```

5. Set the clients back to the old address, as after the move.

If the VPS is lost, fill the data directory from the storage instead of step 2, with
`python3.13 scripts/offsite.py restore ~/.local/share/milepost`. Before you move to a VPS
again, set a new `prefix`.

With a database of about 1 GB and over 100 MB of images, copying to and from a virtual
machine on the same Mac took 3 to 4 seconds. Over the internet it depends on the line.

### Check that the VPS is large enough

Before you move a large database to a VPS, measure how the VPS copes with one of
that size:

```sh
make load-test-vps VPS=my-vps
make load-test-vps VPS=my-vps LOAD_TEST_ARGS="-- -db-mib 2000 -images-mib 300"
```

It fills a new directory on the VPS with made-up data, by default a database of
about 1 GB and 128 MB of images. Then it starts a second server on port 3942 and
measures the time, memory and swap of a start, an idle server with a runner, common
requests, a backup, an export, an import and a start that migrates every agent event.
The report is a Markdown table. The installed server keeps running and its data is not
used, but it is slower meanwhile. If memory runs out, the kernel stops the test
first. The test needs `python3` and about 5 times the size of the database on the disk,
and removes its files at the end.

`-tasks`, `-comments`, `-sessions` and the other options of `internal/cmd/loaddata`
change what the database consists of. Agent events fill the rest of it.

These things grow with the data:

- `milepost data export` and `milepost data import` take longer and need more disk, but
  their memory does not grow with the size of the texts and images. With 10000 tasks of 10
  comments and 128 MB of images (a JSON file of 400 MB), on a virtual machine with 1 GB of
  memory and the command on the same machine, an export took 18 seconds, a Markdown export
  27 and an import 56. The server used at most 104 MiB and the command less than 50 MiB,
  with less than 10 MiB of swap. To move a server, copying the files is still faster
  ([Move the server to the VPS](#move-the-server-to-the-vps)).
- The kept backups take about 34 times the size of the database, see
  [Backup retention](#backup-retention).

## Data, backup and restore

Data lives in `$XDG_DATA_HOME/milepost`, or `~/.local/share/milepost` when that
is unset. Override it with `MILEPOST_DATA_DIR` or `data_dir` in the config file. The
database is `milepost.db` in that directory and backups go to its `backups`
subdirectory.

Worktrees and clones the server creates live in `~/.milepost`.

- `milepost data backup` writes a database backup on the server and prints its path.
  It copies the database only. Images attached to task descriptions and
  comments are files in `task-images` under the data directory (and agent
  message images in `agent-images`), so copy those directories too when you
  restore from a backup.
- `milepost data export --out milepost.json` writes a JSON snapshot of everything,
  including the bytes of task images (base64, so the file can be large).
- `milepost data export --format markdown --out DIR` writes the task images to
  `images/<task ID>/` next to each task file.
- `milepost data import milepost.json` loads a snapshot into an empty database and
  writes its task images back.

An export or import puts a temporary copy of the JSON into the data directory of the
server and removes it at the end, so it needs that much free disk. A Markdown export
needs the same again in the output directory. If a JSON export is killed, delete the
`.milepost-export-*` file it leaves next to the output file.

### Backup retention

Every backup (the nightly one, `make deploy`, `make deploy-vps` and the remote update) goes to
`backups/`. After each one the server keeps the newest backup of each of the
last 14 days, 8 ISO weeks and 12 months that have a backup, which is about 34
files, and deletes the rest. Days without a backup do not use up a slot. The
newest backup always stays. It also deletes `milepost.db.replaced-*` files older
than 30 days.

Each backup is a full copy of the database, so the kept files take about 34 times its
size: roughly 34 GiB for a database of 1 GiB. Lower the numbers in `config.toml` when
the disk is too small for that:

```toml
[backup]
daily = 14
weekly = 8
monthly = 12
replaced_retention = "720h"
```

`daily`, `weekly` and `monthly` may be 0 but not all three, and
`milepost config check` rejects the file otherwise. Only files named
`milepost-<YYYYMMDD-HHMMSS>.db` are pruned. `milepost data prune --dry-run` lists what
would go and `milepost data prune` applies the policy on demand, for example after
you lower a number. It reads the files only, so it works while the server is
stopped.

To restore, start a server on an empty data directory, then run
`milepost data import` with the snapshot.

To go back to a database backup instead, stop the server and run
`milepost data restore <backup file>`. It replaces `milepost.db` and keeps the files it
replaced next to it as `milepost.db.replaced-<time>`. It refuses to run while a
server answers at the configured URL. The remote update (below) uses it for its
automatic rollback.

## Remote update

The web UI can update the server: Preferences, "Server update"
([how to use it](../docs/web-ui.md#server-update)). It installs the
[signed builds](#signed-builds) that CI publishes for `main`, so no Mac has to be
awake and nothing is built on the server. This works for a server on a VPS and for
one on a Mac.

The server only writes down the request. The update itself is a process of its own,
because it stops the server: `milepost updater once` on Linux, which systemd starts
when there is a request, and `milepost updater run` on a Mac, which launchd keeps
running. It works in this order:

1. Download the build and check its signature, commit, size and SHA-256.
2. Check it while the old server still runs: the new binary prints its version, accepts
   your `config.toml`, and starts once on an empty database.
3. Back up the database, stop the server, swap the binary and start it.
4. Wait for the new version to answer. It has 60 seconds, not counting the time it
   spends on migrations. If it does not answer, or stops while it starts, the previous
   binary and the database from before come back.

A build that is older than the running one is refused. To go back, use
`make rollback-vps`.

### Turn it on for a VPS

A server that `make install-vps` of this version installed has the units already, so
start at step 3. Steps 1 and 2 are for an older one, and are run on the Mac:

1. `make deploy-vps VPS=my-vps`. An older binary has no `milepost updater once`.
2. `make install-vps-units VPS=my-vps`. This adds `milepost-updater.path`, which watches
   for a request, and `milepost-updater.service`.
3. On the VPS, add this to `~/.config/milepost/config.toml`:

   ```toml
   [updater]
   enabled = true
   ```

4. On the VPS, restart the server: `systemctl --user restart milepost`. "Server update"
   is now in Preferences.

With a `data_dir` other than `~/.local/share/milepost`, also set the path that
systemd watches, with `systemctl --user edit milepost-updater.path`:

```ini
[Path]
PathExists=
PathExists=/your/data_dir/updater/request.json
```

### Turn it on for a Mac

1. `make deploy`.
2. Register the launchd agent:

   ```sh
   make install-plists
   launchctl bootstrap gui/$(id -u) ~/Library/LaunchAgents/com.ksoichiro.milepost-updater.plist
   ```

3. Add this to `~/.config/milepost/config.toml`:

   ```toml
   [updater]
   enabled = true
   # plist = "~/Library/LaunchAgents/com.ksoichiro.milepost.plist" (the default)
   ```

4. Restart the server and the updater, which read the file when they start:

   ```sh
   launchctl kickstart -k gui/$(id -u)/com.ksoichiro.milepost
   launchctl kickstart -k gui/$(id -u)/com.ksoichiro.milepost-updater
   ```

`repo_path` and `path` in `[updater]` are not used any more, because nothing is built
from a checkout. Remove them. The server warns about them when it starts, and so does
`milepost config check`.

### When something goes wrong

- The log of each update is on the page and in `<data dir>/updater/logs/`.
- "The updater has not picked it up yet" means that nothing looks for the request. On
  Linux, see `systemctl --user status milepost-updater.path` and
  `journalctl --user -u milepost-updater`. On a Mac, see
  `launchctl list | grep updater` and `~/Library/Logs/milepost-updater.log`.
- "The service files changed" means that this version comes with other systemd units or
  plists than the installed ones. An update does not replace them. Run the command
  that the page names, in a checkout of `main` on the Mac.
- After a restart of the machine in the middle of an update, the page says that the
  update was interrupted. Look at the version that runs before you try again.
- `make deploy-vps` and `make deploy` do not need the updater and stay as the way out.
  On the VPS only one update can run at a time, whichever way it was started. The
  other one fails and changes nothing.
- An update from the page keeps the previous binary and database where `make deploy-vps`
  does, so `make rollback-vps` and `make rollback-vps-db` undo it too
  ([Go back to the previous version](#go-back-to-the-previous-version)).

### Who may ask for an update

Only a person in the web UI. The update is not in MCP or the CLI, and the token of an
agent session on a runner does not open this part of the API. The server also answers
403 to a request with `X-Milepost-Actor` unset, `agent`, `claude-code` or `codex`, and
to any request with an `X-Milepost-Agent` header. Any client with the server's token
can set another name there, so this prevents accidents. It does not stop a local process
that tries.

## Signed builds

When all jobs of a push to `main` pass, the `publish` job in
`.github/workflows/ci.yml` signs the binaries and adds them to the release
[`builds`](https://github.com/ksoichiro/milepost/releases/tag/builds):
`linux-amd64`, the file that the e2e flows tested, `darwin-arm64` and
`linux-arm64`. The last two are cross-compiled and not run in CI. A
documentation-only push starts no jobs and gets no build. The newest 150 builds
are kept, and so are the two that the `skew` job tests as runners: the last build of
the runner protocol before the current one, and the first build of the current one.
"Server update" in the web UI installs the newest ([Remote update](#remote-update)).
`make deploy` and `make deploy-vps` build on your machine.

To check a build as a machine would, without a login:

```sh
go run ./internal/cmd/publish check            # the newest build
go run ./internal/cmd/publish check <commit>   # the full commit
go run ./internal/cmd/publish check -out DIR   # also unpack the binaries there
```

It verifies the signature, the commit, the size and the SHA-256, and prints what
the build is. A build from before a platform was added has no file for it. The
check says so and passes.

### Create the signing key

Once per repository, before the first build is published. You need admin access
to the repository and a signed-in `gh`.

1. On GitHub, open Settings, Environments, and create the environment `builds`.
   Under "Deployment branches and tags" choose "Selected branches and tags" and
   add the branch `main`. Without this limit a workflow on any branch could sign.
2. Create the key and store it. The private key goes through the pipe straight
   into the secret, so it is never shown or written to a file:

   ```sh
   go run ./internal/cmd/publish key | gh secret set BUILDS_SIGNING_KEY --env builds
   ```

3. Add the line it prints after `Public key:` to `publicKeys` in
   `internal/updater/release/keys.go`, and merge that. The public key is not a
   secret. The publish job fails when a signing key has no match there.

GitHub never shows a secret again, so there is no copy of the private key. That
is fine: a lost key is replaced as described below.

### Change the key

There are two secrets, `BUILDS_SIGNING_KEY` and `BUILDS_SIGNING_KEY_NEXT`. Every
one that is set signs, and a machine needs one signature that it knows. So the
new key goes into the free secret, and both sign until every machine knows the
new one:

1. Create the new key in the secret that is not set (`gh secret list --env builds`
   shows which one is), for example:

   ```sh
   go run ./internal/cmd/publish key | gh secret set BUILDS_SIGNING_KEY_NEXT --env builds
   ```

2. Add its public key to `publicKeys` **next to** the old one and merge. Do this
   right away, because publishing fails until the source knows the key.
3. Update the server to that commit or a newer one and wait until every runner
   shows "Same as the server" in Preferences.
4. Delete the old secret (`gh secret delete BUILDS_SIGNING_KEY --env builds`) and
   remove its public key from the source. The new key stays where it is, and the
   next change uses the other secret.

### When the key is lost or leaked

Replace it at once and update each machine by hand one time, because the
binaries in use do not know the new key:

1. Create a new key with the command of "Create the signing key". It overwrites
   `BUILDS_SIGNING_KEY`. When `BUILDS_SIGNING_KEY_NEXT` holds the lost key, delete
   that secret.
2. Replace the lost public key in `publicKeys` with the new one and merge.
3. Update the server with `make deploy-vps VPS=my-vps` (or `make deploy` on a
   Mac) and each runner with `make install` and a restart of its agent.

After a leak, a binary that still has the old public key accepts files signed
with the leaked key until step 3 is done.

## Connect Claude Code

Install the plugin:

```sh
claude plugin marketplace add ksoichiro/milepost
claude plugin install milepost@milepost
```

To install the plugin from a local clone instead (to try a change to it, say),
add the clone: `claude plugin marketplace add /path/to/milepost`.

The plugin registers the MCP server `milepost` (stdio, actor `claude-code`), a
SessionStart hook that tells the agent which project the current repository
belongs to and which language to write in, and the skill `milepost:milepost-workflow`.

Requirements:

- A running milepost server.
- A `milepost` binary new enough to have `milepost agent context`. Rebuild and
  reinstall it after updating.
- Each project's repository path set, so the agent can match a repository to
  its project. Use the web UI project settings or
  `milepost project update PREFIX --repo-path /abs/path`.

The plugin finds the binary through the plugin option `milepost_path`, then
`milepost` on `PATH`, then `~/.local/bin/milepost`, `$GOBIN/milepost`, and
`~/go/bin/milepost`. Claude Code started from
a GUI may not have your shell's `PATH`, so set the option when the
binary is elsewhere:

```sh
claude plugin install milepost@milepost --config milepost_path=/abs/path/milepost
```

Change it later with `/plugin configure milepost@milepost`.

### Manual setup

Without the plugin, add the server by hand:

```sh
claude mcp add milepost -- ~/.local/bin/milepost mcp stdio --actor claude-code
```

stdio is the recommended transport for Claude Code because the actor is fixed
per process, so every change is attributed to `claude-code`. Other MCP clients
can use the HTTP endpoint at `/mcp` instead. There the actor comes from the
`X-Milepost-Actor` header, and defaults to `agent` when the header is absent.

Agent sessions that milepost starts (Start agent, auto start, auto resume) do not
need the installation. The server carries the plugin and loads it into each
task session, so those sessions have the tools, the skill and the hook whatever
your own `claude` setup contains. A plugin you installed yourself is replaced
by it inside those sessions.

### Migrating from `claude mcp add`

After installing the plugin, run `claude mcp remove milepost` so the tools are not
registered twice. Plugin tools are named `mcp__plugin_milepost_milepost__*` instead of
`mcp__milepost__*`, so update any permission rules that use the old prefix.

### Remote `/mcp` through Tailscale Serve

By default `/mcp` rejects requests whose `Host` header is not a loopback
address with 403 Forbidden. This protects against DNS rebinding, but it also
blocks requests that Tailscale Serve forwards with the public host name. To use
`/mcp` from other devices, set this in `~/.config/milepost/config.toml` on the
server machine and restart the server:

```toml
mcp_remote = true
```

`MILEPOST_MCP_REMOTE=1` does the same. Set a token alongside it (a token file or
`token_command`, see [Optional bearer token](#optional-bearer-token)) so that
only clients holding the token can reach the API and MCP. stdio needs none of this
because `milepost mcp stdio` talks to the server over the API.

### Asking about milepost itself

The MCP tool `get_usage_docs` returns the user documentation embedded in the
running binary, so an agent can answer "how do I set this config key" without
the repository. Without the tool, `milepost docs` lists the documents and
`milepost docs deploy` prints one. Neither needs a registered project.

## Connect Codex

Install the same plugin from Codex:

```sh
codex plugin marketplace add ksoichiro/milepost
codex plugin add milepost@milepost
```

To install the plugin from a local clone instead (to try a change to it, say),
add the clone: `codex plugin marketplace add /path/to/milepost`.

Codex reads `plugins/milepost/.codex-plugin/plugin.json`. It registers the MCP
server `milepost` (stdio, actor `codex`), the skill `milepost:milepost-workflow` and a
SessionStart hook and a PreToolUse guard. The `instructions` rules arrive through
MCP. Codex does not trust plugin hooks until you approve them with `/hooks`, so
both hooks may stay off. Without the context hook, `list_projects` still tells
the agent which language to write in for each project. milepost also supplies the
guard as a session hook to its own Codex task sessions. Codex's hook review and
trust requirements apply to that hook too.

Codex plugins have no options, so the binary is found through `MILEPOST_PATH`
(absolute path, set it in the environment Codex starts in), then `milepost` on
`PATH`, then `~/.local/bin/milepost`, `$GOBIN/milepost`, and `~/go/bin/milepost`. The requirements above apply.

## Instructions for tracked repositories

Nothing needs to be pasted into the CLAUDE.md of tracked repositories. The MCP
server sends usage instructions to every client, over stdio and `/mcp`. They
say to match the project by its repository path, to write in the project's
`refine_language`, to record pull requests with `link_pull_request` and comment commit SHAs
on the task, to never write milepost task IDs into the repository (files, commit
messages including merge commits, branch names, PR titles or bodies), and to
register follow-up work as tasks. The plugin adds the session hook and the
`milepost:milepost-workflow` skill on top.
The Claude Code and Codex plugins also install a `PreToolUse` hook that runs `milepost agent guard`
before `git push` and `gh pr create/edit` and denies the call when the branch
name, the unpushed commits (messages and added lines), the PR title or the PR
body contain an ID of the repository's project. Run `make deploy` and restart
the agent session to pick it up. Codex skips the guard until its hook is
trusted, and hook failures can allow the command to run. To let a command
through on purpose, put `MILEPOST_ALLOW_TASK_IDS=1` in front of it.

### Scoped OAuth for remote MCP

OAuth is optional. Keep the listener on loopback and the HTTPS proxy on
the trusted tailnet; do not use Funnel or otherwise publish this service.
Use the root URL rather than a proxy path prefix. Keep the existing owner
token configured. Then opt in on the server:

```toml
mcp_remote = true
mcp_oauth_origin = "https://your-server.your-tailnet.ts.net"
```

Restart milepost after changing configuration. In your local Codex
configuration, add a Streamable HTTP server pointing to the exact
`<mcp_oauth_origin>/mcp` URL. Do not configure the owner token as a bearer
token for that client.

```sh
codex mcp add milepost-remote --url https://your-server.your-tailnet.ts.net/mcp
codex mcp login milepost-remote --scopes tasks:read,tasks:write
```

Allow the native client to use a local loopback callback. In the browser,
check the OAuth consent page's host, client label and callback. Enter the
owner token only on that page and enter only the project prefixes the
client needs. Tick the write box only when it should create or update
tasks, edit its own comments, reorder tasks, manage links between granted tasks,
or record pull requests and branches. Try the first connection with a disposable project.
The resulting access token is for MCP only and lasts at most one hour.
The client can read the tasks of the granted projects and the URL of each
project's GitHub repository, so that it knows which one to work in. The URL
names the owner and the repository even when it is private, but gives no access to
GitHub. If a project shows no URL, check that its settings have a repository
path and that `git remote get-url origin` there names a github.com repository;
a corrected remote shows up within a minute.
The grant lasts thirty days; refresh tokens rotate. Using a spent refresh
token again for its original client revokes that grant.

The owner can list grants with `GET /oauth/grants` and revoke an individual
grant with `DELETE /oauth/grants/<ID>`, authenticated with the existing
owner credential. Supply its bearer header from a local secret manager or
stdin; do not put the token in a URL, command history, or MCP configuration.
Revoking a grant blocks its future MCP calls and its refresh token. It does
not change the legacy CLI, stdio, Web UI, or the owner's bearer credential.
