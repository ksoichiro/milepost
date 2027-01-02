# Update the server and the runners from the web UI

Status: decided by the owner on 2027-01-01. The published builds, the
update of the server and the runners that follow it are built.

Before this design an update took a Mac that is awake: `make deploy-vps` built
there and copied the binary to the VPS, then each runner needed `make install` and
a restart by hand. This document compares the ways to start both from the web UI,
records the one that was chosen, and sets how far apart the versions of server and runner may be.

It changes parts of three older designs. [Section 9](#9-earlier-decisions) lists
what stays and what changes:
[remote update](2026-11-09-fuda-remote-update-design.md),
[remote runner](2026-12-27-milepost-remote-runner-design.md) and
[Linux VPS](2026-12-29-milepost-linux-vps-design.md).

## 1. Goals

- Update the server on the VPS with one press, from a phone, while every Mac
  sleeps.
- Runners follow on their own, also after `make deploy-vps` and after a
  rollback.
- An update can always be reached, however many versions were skipped.
- A build that does not start never takes production or a runner down for good.

Not goals: updating without a person pressing the button (the server),
restarting agent sessions, release channels, a build for Windows, and support
for binaries that other people download.

### Decided before this document

- The preferred source of binaries is GitHub Actions. This document checks that
  choice for safety and effort.
- One protocol generation of difference is guaranteed and CI looks for breaks.
  Updating still has to work across two or more.
- A runner updates after the server by itself. It takes no new jobs, lets the
  running ones end, then restarts. Agent sessions go on.

### Decided with this document

- CI builds, and every machine fetches the binary (option A in section 3).
- An Ed25519 signature proves where a binary comes from.
- The updater on a Mac stops building from a checkout and uses the same
  binaries. `make deploy` and `make deploy-vps` stay for recovery.
- The compatibility rules in section 6.

## 2. What was found

Measured or read on 2027-01-01.

| Subject | Finding |
| --- | --- |
| VPS | Debian 13, x86_64, 1 CPU, 961 MB memory (436 MB available) and 2 GB swap, 85 GB of disk free. `curl`, `python3` and `sha256sum` are there. `git`, `go`, `node` and `gh` are not |
| VPS reaches GitHub | Yes, over HTTPS |
| Memory of a build, on a Mac | 1.06 GB peak for the Vite build alone, 0.76 GB for a cold Go build with `-p 1` |
| Disk of a build | 572 MB `node_modules` and 264 MB Go cache |
| Binary | 42 to 45 MB for each platform, 19 to 21 MB with gzip |
| Build for macOS | Cross-builds without cgo. The Go linker signs arm64 ad hoc. Built on a Mac here, a Linux host has not been tried |
| Repository | Public, so release files need no login to download |
| CI on `main` | 6 to 8 minutes. 3 of the last 59 finished runs failed, so the head of `main` is not always good |
| Pace | Up to 21 merges into `main` in a day |
| Actions settings | Only GitHub's own actions and `pnpm/action-setup` are allowed. The default token is read only, a job can ask for more |
| Heartbeat | The server answers a runner even when its protocol is not supported. The answer has no version of the server |
| Unknown fields | The server refuses a request body with a field it does not know. Clients ignore unknown fields in answers, and unknown headers do no harm |
| Protocol | Went from 1 to 4 in two days |
| Tests for old versions | None run an old build. A few tests send an older protocol number with today's messages |
| Agent sessions | A host runs in a session of its own (`setsid`) and keeps the old program in memory. Hooks start the new one from disk |
| Session tokens | Open a fixed list of routes. The updater is not on it |

Not checked: `ssh` from a launchd agent on the Mac, which only option B needs,
and a build on the VPS itself. A build there was not tried because it would
compete with production for memory.

## 3. Where to build and how to deliver

| | A. CI builds, machines fetch | B. Mac builds and sends | C. VPS builds | D. CI builds and pushes to the VPS | E. CI builds the web UI, VPS builds Go |
| --- | --- | --- | --- | --- | --- |
| Works while the Mac sleeps | Yes | **No** | Yes | Yes | Yes |
| Runners get the binary | The same way | Each from the Mac, or its own build | Each builds | Needs another way: GitHub cannot reach a laptop | Each builds |
| New access | None. Downloads are anonymous | The server gets to run a build and `ssh` on the Mac | None | **CI holds an SSH key to production** | None |
| Main risk | A false binary in the release, closed by a signature | Anyone in control of the server runs work on the Mac | npm and Go packages run their install steps beside the database | A leaked key opens the VPS | As C for Go |
| VPS memory | A download of 21 MB | The same | **Over 1 GB, more than it has** | The same as A | 0.76 GB, more than is free |
| VPS disk | 90 MB for two binaries | 90 MB | About 1 GB and the toolchains | 90 MB | 350 MB and Go |
| Built from a commit that passed CI | Always | Not checked | Not checked | Always | Half |
| To set up | Publish job, one signing key | Agent on the Mac, job kind, key for `ssh` | `git`, Go, Node, pnpm on the VPS | SSH key, firewall rule, trigger from the web UI to GitHub | A, and Go on the VPS |
| To maintain | Key, old files | Two machines that have to agree | Toolchain versions on the VPS | Key, and a token on the VPS to start the workflow | Both |
| GitHub is down | No update, `make deploy-vps` still works | Works | No fetch | No update | No update |

**Chosen: A.** It is the only one that serves server and runners in the
same way and works while the Mac sleeps without giving anybody new access. B
fails the main goal. C and E do not fit in the memory of the VPS. D opens
production to the outside and still leaves the runners to solve.

### Where the files are kept

| | Login to download | Kept for | Judgement |
| --- | --- | --- | --- |
| GitHub Release files | None | Until deleted | **Chosen** |
| Workflow artifacts | Token on every machine | 90 days at most in a public repository | A secret to spread and renew |
| Container registry | Anonymous token exchange | Until deleted | A protocol more, for nothing in return |
| Own storage (R2) | Public bucket or key | Own rule | One more account that can break an update |

One release with the tag `builds`, marked as a prerelease, holds the files of
many commits:

```
<commit>.json                 manifest
<commit>.json.sig             signature of the manifest
<commit>-linux-amd64.gz
<commit>-darwin-arm64.gz
<commit>-linux-arm64.gz
latest.json, latest.json.sig  copy of the newest manifest
```

A release for each commit would add hundreds of tags to every clone and notify
everyone who watches the repository. With one release a machine that knows the
commit also knows the address, so it needs neither the GitHub API nor its rate
limit. The price is that GitHub's immutable releases cannot be used, since files
are added all the time. The signature covers what they would protect.
`darwin/amd64` is added when a machine needs it.

`linux-arm64` was added later, for runners on Arm Linux machines. Builds from
before that have no file for it, and their signed manifests stay as they are. So
`publish check` verifies the files that the manifest names and prints the
platforms it does not name. It fails on a missing platform only when the
manifest names none at all. The publish job still refuses to publish a build
that lacks a platform.

The publish job keeps the newest 150 commits, because a release holds at most
1000 files and each commit has five, 750 in all. The last build of protocol N-1
and the first of N stay longer, for the `skew` job (section 6). A runner that is
away for so long that its target is gone says so, and the next server update
solves it.

### Which commits are published

A `publish` job in `ci.yml` needs every other job and runs only for a push to
`main`. So a file in the release means that this commit passed.

- A commit that failed is never offered. The newest one that passed is.
- A documentation-only commit starts no CI and gets no build. The binary embeds
  four documents (`README.md`, `docs/configuration.md`, `docs/web-ui.md`,
  `deploy/README.md`), so their text arrives with the next code change. This is
  accepted.
- Two runs can end in the wrong order. Publishing runs one at a time and
  replaces `latest.json` only with a higher `sequence`.
- The Linux binary is the file that the e2e job tested, not a second build.
  The other two are built in the same job and only cross-compiled, never run there.

### How a false file is caught

| | Catches | Cost | Judgement |
| --- | --- | --- | --- |
| HTTPS and a checksum in the same release | Damaged downloads | None | Anyone who can write to the release changes both |
| GitHub attestation (Sigstore) | Files not built by this workflow on `main` | No key. A large library in the binary, or `gh` on the VPS, and a trust root that has to stay current | Good, but heavy for two machines |
| **Ed25519 signature of the manifest** | Files not signed on `main` | A key pair made once. Checked with Go's standard library, offline | **Chosen** |

Agents on the Mac use the owner's `gh`, so they could write to a release by
mistake, and a workflow on any branch can ask for write access. That is why a
checksum alone is not enough. The private key is a secret of a GitHub
environment that only `main` may use, so a branch cannot sign. The public key is
in the source.

The manifest:

```json
{"format": 1, "commit": "<40 hex>", "sequence": 1234, "version": "4863d7331a2b",
 "subject": "fix(usage): ...", "built_at": "2027-01-01T02:20:00Z", "protocol": 4,
 "files": {"linux-amd64": {"name": "...", "sha256": "...", "size": 20676143},
           "darwin-arm64": {...}, "linux-arm64": {...}}}
```

`sequence` is the number of first-parent commits up to this one. A machine
checks the signature first, then that the commit is the one it asked for, then
size and SHA-256 of the file.

The binary accepts a list of public keys. To change the key, both sign until
every machine knows the new one. When the private key is lost, update once by
hand (`make deploy-vps`, `make install`).

What this does not stop: someone who can merge into `main` or owns the GitHub
account. They can change milepost today as well.

## 4. Updating the server

The design of the remote update stays: the server only writes `request.json`, a
separate process does the work and writes `status.json` and a log, and the web
UI reads those. Two things change. The binary is downloaded instead of built,
and the separate process also runs under systemd.

```mermaid
sequenceDiagram
    actor Owner
    participant Server
    participant Updater as Updater (own unit)
    participant GitHub
    Owner->>Server: Update to commit X
    Server->>Updater: request.json
    Updater->>GitHub: manifest, signature, binary of X
    Updater->>Updater: verify, start once on an empty database
    Updater->>Server: back up the database
    Updater->>Server: stop, swap, start
    alt healthy within 60 s, migrations not counted
        Updater->>Owner: Updated
    else
        Updater->>Server: old binary and backup back, start
        Updater->>Owner: Rolled back, with the reason
    end
```

**The process on the VPS.** A user unit `milepost-updater.path` watches for
`request.json` and starts `milepost-updater.service`, which runs
`milepost updater once`. Nothing of it stays in memory between updates, which
matters with 1 GB. It is a unit of its own, so it survives the stop of the
server. On a Mac the launchd agent keeps waiting as today.

**One implementation of the steps.** The Go updater gets two seams: where the
binary comes from, and how the service is started and stopped (launchd or
systemd). `scripts/vps-remote.sh` is not called from it. The script stays as
the second way in, so a bug in the Go updater does not block its own repair.
Both take the same lock file (`flock`), so they never run together. Both keep
`milepost.prev` and `pre-update.db` in the same places, so
`make rollback-vps` also undoes an update from the web UI.

**Checks before the stop.** Signature and checksum, `milepost version`,
`milepost config check` with the production file, and one start on an empty
database. The migration test on the machine goes away, since CI ran it for the
same commit.

**Skipping versions.** Migrations are never removed or merged, so any older
database can go straight to the newest version. Unknown config keys only warn.

**Changed units.** The binary knows the unit files it was built with. When the
installed ones differ, the section says "The service files changed" and names
the command (`make install-vps-units`, or `make install-plists` on a Mac). The
updater does not replace them: a bad unit cannot be undone by swapping the
binary.

**Who may ask.** The request stays refused for agent names and for every request
with the agent header, and stays out of CLI and MCP. On the VPS it is stronger
than before: sessions on a runner have a session token, and the server refuses
the updater to it whatever the headers say. A program with the server token can
still pretend to be a person. It can reach only a signed build of `main`, never
an address or a command, so the worst case is a restart. The server also
refuses a build with a lower `sequence` than the running one. Going back is
`make rollback-vps`.

## 5. Updating the runners

### How a runner learns about it

The heartbeat answer gets `server_commit`. It is not a job, because a runner
that needs an update gets no jobs. The runner compares it with its own commit
and moves to it, newer or older. So it also follows `make deploy-vps` and a
rollback, and an offline runner catches up at its first heartbeat.

The server sends the commit and nothing else. Repository, file names and public
key are in the runner's binary. A server under someone else's control can at
most move a runner to another signed build of `main`.

```mermaid
stateDiagram-v2
    [*] --> Current
    Current --> Downloading: server has another commit
    Downloading --> WaitingForBuild: not published yet
    WaitingForBuild --> Downloading: every 5 minutes
    Downloading --> Draining: verified and checked
    Downloading --> Failed: check failed
    Draining --> Restarting: no job runs
    Restarting --> Current: first heartbeat accepted
    Restarting --> Failed: old binary back
    Failed --> Downloading: Retry, or another server commit
```

- **Download first, then drain.** A failed download costs no work.
- **Draining.** The worker sends claims with no free slot, which still brings
  cancellations, and keeps its heartbeat. Unlike today's stop, jobs that only
  read are not handed back: they run to their end. AI jobs end at their time
  limit and a merge check after 30 minutes at most. Draining itself has no
  limit. The row names what it waits for, and canceling that job ends the wait.
- **New work meanwhile** goes to the next runner in the project's list, or
  waits, as if the runner were offline. The reason says "mac is updating".
- **Agent sessions** keep running. Their host is a process of its own, and the
  runner finds them again after the restart, as it does today.

### A binary that does not start

| | Covers | Judgement |
| --- | --- | --- |
| Check before the swap only | Wrong platform, bad config, no connection | Not a crash in normal work |
| Separate updater agent on each runner | All of it | Another launchd agent to install, for a machine without a database |
| **Check, and a trial start** | All but a hang | **Chosen** |

1. Before the swap the new file runs `milepost runner check`: it loads the
   config and the runner's token and asks the server for its health.
2. The swap is a rename, and the old file becomes `milepost.prev`. The runner
   writes "on trial" into its state file and exits. launchd starts the new one.
3. Each start on trial counts. The first accepted heartbeat ends the trial. The
   third start without one, or a heartbeat that the server refuses, puts
   `milepost.prev` back and exits. A server that is down does not count.

A new binary that hangs is not covered. The runner shows as offline, and
`make install` with a restart repairs it.

A commit that failed is not tried again until the owner presses "Retry" or the
server has another one, so a bad build cannot loop.

### When a runner does not follow

- It was built from a commit with local changes ("Local build"). A developer's
  own build is not replaced.
- `auto_update = false` under `[runner]` in its config.
- Its binary cannot be written, for example when a package manager owns it.
- The server does not announce a commit, because it is older than this feature
  or is a local build itself.

The row in Preferences says which. The runner keeps working as long as its
protocol is supported.

The step to the first version with this feature is manual, once for each
runner.

## 6. Compatibility

### What is guaranteed

| Pair | Guarantee |
| --- | --- |
| Server and runner, same protocol or one apart | Everything both know works. New features may be missing |
| Server and runner, further apart | No jobs. Heartbeat, results of jobs already running, and the update work |
| Agent host and hooks started before an update | As for a runner: one generation |
| CLI and MCP with a newer server | One generation |
| CLI and MCP with an older server (after a rollback) | Not guaranteed. An unknown field is refused. The runner follows the rollback in minutes |
| Web UI and server | Always equal, the server delivers it. An open page offers a reload |

So "the same commit on every machine" is no longer a rule. It is where the
machines end up by themselves. `deploy/README.md` and the last line of
`scripts/vps.sh` change with the implementation.

### The update contract

To update across any distance, a small part never changes, whatever the protocol
number is:

- the address, method and login of the heartbeat, and its required fields as of
  protocol 4. No required field is ever added
- `server_commit` in the answer
- the address of a job's result
- the names of the release files, manifest format 1 and a signature by a key
  that old binaries know

If it ever has to change, the old form is served beside the new one.

### When to raise the protocol number

| Change | Raise it |
| --- | --- |
| New optional field in an answer or a job's payload, and the old behaviour is fine without it | No |
| New field in a request | No, but the server must first say that it accepts it (as `accepts_load` does) |
| New header | No |
| New kind of job | Yes, with its `MinProtocol` |
| New field the runner must understand to do the job right | Yes |
| Field removed or renamed, or its meaning changed | Yes, in two steps |

A break takes two generations, because the server serves the one before. In
generation N the new form is added and the old one marked deprecated. In N+1 the
old form goes.

Several changes between two published builds can share one raise. The number
counts what a runner has to know, not merges.

### How CI finds a break

1. **Snapshots.** At each raise, the schemas of what runner, host, CLI and MCP
   use are stored in the repository: the API operations from `openapi.json`, and
   payload and result of each kind of job, which the API describes only as JSON.
   A test compares today's schemas with the snapshots of N and N-1. It fails for
   a missing operation, answer field or accepted value, a new required request
   field and a changed type. Forms marked deprecated are left out of the
   snapshot of N.
2. **Old binaries.** A `skew` job downloads the last published build of N-1 and
   the first of N and runs each as a runner against the new server, with the
   stub for `claude`: register, one AI job, one session from start to finish.
   It skips what cannot exist and says so in the log: a build of a protocol
   before 4, and one of N in the change that raises the protocol to N. Any other
   missing build fails the job.
3. **The way out.** The same job takes the oldest build that can update itself
   and lets it move to the new one. This proves the update contract over any
   distance.

Schemas do not show a changed meaning. The old binaries find some of it, review
has to find the rest.

### Long sessions

A host can run for days, over several updates. New hosts send their protocol as a
header, which they do not do today. One that sends none counts as protocol 4.
When an update would leave a host more than one generation behind, the
dialog lists its session with "Restart this session after the update". Nothing
is stopped.

## 7. How the owner uses it

**When.** In the morning, or after a merge they want to use. Nothing has to be
running on a Mac.

**Where.** Preferences, "Server update". The palette has "Preferences: Server
update" as today.

```
Server update
  Running        4863d7331a2b   fix(usage): show and refresh ...
  Latest build   9ab01c22ff10   feat(tasks): ...       12 commits newer, see changes
  [Check for updates]  [Update]

Runners
  mac       Online   4863d7331a2b   Same as the server
  studio    Online   1f00aa9be012   Updating: waiting for 2 jobs
  laptop    Online   77aa01bc2d3e   Update failed: did not start. Still on the old version  [Retry]
```

1. Open the section. "Latest build" is the newest commit of `main` that passed
   CI. Just after a merge it can take about 10 minutes to appear. "See changes"
   opens the comparison on GitHub. "Check for updates" looks again now. It
   changes nothing.
2. Press "Update". The dialog names the commit and what the restart interrupts
   on the server. When the update skips protocol versions, it names the runners
   that get no jobs until they have followed, and the sessions to restart
   later. Agent sessions and jobs on runners are not stopped.
3. Press "Update" in the dialog. The steps are Downloading, Checking, Backing up
   the database, Replacing the binary, Waiting for the new server. The page
   says "Reconnecting" for a moment. Closing it does not stop the update.
4. It ends with "Updated to ...", and the page offers a reload. If the new
   server does not start, it ends with "Rolled back: ..." and the old version
   runs with the database from before. Read the log below it. There is nothing
   to repair before the next try.
5. The runners follow. There is nothing to press. A row goes through
   Downloading, "waiting for 2 jobs" and Restarting to "Same as the server". A
   Mac that sleeps does it after it wakes.
6. "Update failed" on a runner shows the reason. It works on with the old
   version. Press "Retry" after fixing the cause. "Retry" is for a person, like
   "Update".

**When the web UI does not open**, use `make deploy-vps` or `make rollback-vps`
from a Mac, as today. The runners follow either one. After `make deploy-vps`
with a commit whose CI still runs, a runner shows "Waiting for the build".

**Once, before the first use:** create the signing key and store it in GitHub,
update server and runners by hand to the version with this feature, and install
the new units on the VPS. `deploy/README.md` gets the commands.

## 8. Implementation notes

- **Commit.** The binary gets the full commit and whether the tree was clean
  through `-ldflags`, next to the version. Go's own stamp was missing in a build
  from a worktree. `milepost version --json` prints them with the protocol
  number, and the publish job refuses a binary that is not a clean build of its
  commit.
- **Signature file.** `.sig` holds one base64 signature per signing key, one on
  each line. A machine accepts the manifest when one of them fits a key it knows.
- **Subject.** For a merge of a pull request, `subject` is the title of the pull
  request, not "Merge pull request ...".
- **Version text.** `git describe` has to ignore the tag `builds`
  (`--match 'v*'`), or versions change their form in every clone that fetched
  it.
- **Heartbeat.** The runner reports its update (state, commit, message) only
  after the answer said `accepts_update`. `retry` in the answer is a counter
  that "Retry" raises.
- **Config.** `[updater] enabled = true` replaces `repo_path`. The old keys
  `repo_path` and `path` only warn.
- **States.** `downloading` and `checking` replace `testing` and `building`.
- **Release job.** It needs `contents: write` and the environment with the key,
  for this job only. It takes the binaries from the e2e job and does not run npm,
  whose packages could read the key.

Tests name the failure they stand for: wrong signature, signed manifest of
another commit, wrong checksum, cut download, missing build, no disk space, new
server that exits, migration that fails, both update ways at once, runner that
crashes on trial, server down during a trial, job that ends while draining,
restart of the Mac in the middle, and rollback of the server with a newer
runner.

### Order of delivery

1. Commit in the binary, and the publish job with the signature.
2. Snapshots, the `skew` job, and the rules above in the documents.
3. Server update on systemd and launchd from the published files.
4. Runners that follow, and their rows in the section.
5. Remove the build on the machine from the updater.

Each is useful alone. 2 comes before 4, since automatic updates rely on it.

## 9. Earlier decisions

| Decision | Where | Now |
| --- | --- | --- |
| Build on the Mac | Linux VPS, section 3 | **Changed** for updates from the web UI. Kept for `make deploy-vps` as the way to recover |
| The VPS builds nothing | Linux VPS, section 3 | Kept |
| No `[updater]` on the VPS | Linux VPS | **Changed** |
| Runners run the same commit as the server | Linux VPS, section 2 | **Changed** to one protocol generation |
| No GitHub Release, no prebuilt files | Remote update, sections 1 and 5 | **Changed**: one prerelease with builds of `main`. Still no versions or channels |
| The updater builds in a worktree | Remote update | **Changed**: it downloads, on a Mac too |
| No automatic updates | Remote update, section 5 | Kept for the server. **Changed** for runners, which follow it |
| Separate process, swap by rename, rollback with the database | Remote update | Kept |
| Only a person starts an update | Remote update | Kept, and stronger for sessions on runners |
| Running work is named, not waited for | Remote update | Kept for the server. Runners wait |
| Updating a runner from the web UI is not a goal | Remote runner, section 1 | **Changed** |
| Own protocol number and the one before | Remote runner | Kept, now checked by CI |
| The server never sends a command to a runner | Remote runner | Kept: it sends a commit |
