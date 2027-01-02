# What agentbus's own commands touch outside the bus, and what they become in a service mode

- Step S0, second half, of [the three modes](2027-01-02-server-mode-design.md). The first half is [busmon's list](2027-01-02-server-mode-busmon-files.md). A list and proposals; no code.
- Base: PR 1456 at `43ded4dd`. Made by `git grep` over `cmd/agentbus` and the packages it calls: each call to `os` file functions, `exec`, `config`, `service`, `backup`, `projfiles`, and the 85 or so
  commands that `agentbus help` lists. **Not run**: no command was traced, so an access made by a program that agentbus starts (git, a client) is known only by the program's name.

## 1. In short

**The list is long and the change is small.** Most commands are typed by agents, in their own worktree: they are the team already, and change nothing. What matters is who types the command.

| Who types it | What changes |
|---|---|
| an agent, or a service of the team | nothing |
| a person, about the bus alone | nothing: the socket is enough |
| a person, about the team's files or services | goes through the team's door (spec §6) |
| root | install, update, remove |

One point was missed by r3 and needs its own answer: **backups** (§4).

## 2. The commands

| Group | Commands | Touches outside the bus | In a service mode |
|---|---|---|---|
| talk on the bus | `status summary report reports notify cmd reply thread show listen subscribe challenge verdicts review gate pilot agents pane board idea asks answer handoff park checkback swaps audit pause ci mine merge-queue missions mission` | at most the command's own text file (`--file`), and git for a head's sha | **as today**, for a person and for an agent |
| an agent's work in its worktree | `deliver verdict plan merge promote retro mem run check doctor draft peer code-intel statusline refresh usage budget` | git, `gh`, `glab`, `sh -c` of the project's checks, the client's own files, `systemd-run --user --scope` | **as today**, as the team. Typed by a person in the team's clone, git refuses the other account's repository, and the message must name the door's command or say that it is the agent's to run |
| the long-running ones | `dispatch missions holder service run broker run supervise agent-enter` | run folders, logs, each client | **as today**, started by §5 of the spec |
| start and stop a team | `up start down restart resume suspend holder drain reload pop retire swap self-repair service` | `service.PathsFrom`, environment files, `systemctl --user`, `loginctl`, run folders | **door** |
| what the machine has | `projects info past health tokens economy quota models limits` and the logs of `service` | the same folders, read; each client's sign-in for quotas | **door**, one answer of facts. What busmon's rows 14, 24, 25 and 28 need is the same answer |
| settings of the team | `config set`, `create`, `delivery-base`, `notifications`, `acl` | `config.toml`, `projects/*.toml`, `notify.toml` | **door**. `acl` leaves with Redis |
| settings of the person | `config` for the keys that only busmon reads, `identity` | the person's `config.toml` | **own** |
| the person's memory | `mem person` | `D/memory/person`, its git | **door** |
| a terminal | `attach screen` | the holder's socket | **door** |
| a copy and its return | `backup restore history` | archives, the history folder, `age`, `backup.after_command` | §4; `history` is read from the team's folder |
| put in place | `setup update broker install` and the services' files | `/usr/local/bin`, `/etc`, accounts | **root**, by `server install` and `update` |
| alone | `help version term fake-client node serve limits machine` | nothing of another account, or the node's own folder | **own** |

`node serve` runs on the other machine under the account that ssh names there. The mode changes nothing to it.

## 3. Programs that run another program

These are the places where a file decides what runs. In a service mode each must run as the team, never as a person or as the keeper:

| Where | What is named, and by which file |
|---|---|
| `git`, in about 20 commands | the repository's `.git/config` |
| `mission/git.go`, `noderun.go`, `checkgate.go` | the project's checks: `scripts/check.sh`, the mission's test command |
| `quotacmd.go` | `sh -c`, from the command line (`--then`) |
| `backupcmd.go` | `backup.after_command` |
| `start.go`, `up.go`, `resumeall.go`, `reportresume.go` | the agents' clients, by `roles.toml` |
| `initstart.go`, `deliver.go` | the credential helper of git, `gh`, `glab` |

**The keeper runs none of them.** It runs one program only: `ssh`, for a remote agent's link, with arguments taken from a person's record and none from the team.

## 4. What r3 had missed: backups

Today `agentbus backup` reads the project through the broker and writes one archive with the team's own account. With two accounts:

- r3 put the archives in the keeper's folder, where the team cannot write. So nobody could have made them;
- put in the team's folder instead, an agent could **change an archive, and a person's restore would bring a forged approval into the keeper's file**. The separation would be lost through the back door.

So, in secure: **the keeper copies its own files**, on the team's or a person's request and every day, into `/var/lib/agentbus/backups` (0700). The broker gains one request for it, `backup`: make a copy now, or list those that exist; no path in it. The team copies its own (settings, history, memory) as today. A restore of a
project takes the keeper's copy. An archive from elsewhere can be restored by root only, its records written again in a new file, and the audit says that its approvals were not checked. In simple, the archives are the team's like the rest, and a person may restore any. The copy of `backup.after_command` to another machine stays the team's, and useful: it
can read the project through the bus, so nothing new leaves. It is not the one to trust for approvals.

## 5. What is left in S0

The acceptance tests. They name paths, messages and commands that the spec's r4 proposes, so they are written once r4 is agreed.
