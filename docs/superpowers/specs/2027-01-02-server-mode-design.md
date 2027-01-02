# Three modes: classic, simple, secure

- Status: r3, a draft to work on with the person. Nothing is built. **Decided by the person on 2027-01-02: three modes to choose from** (§2). r1 had two.
  r3 adds the list of what busmon reads (S0, §6) and splits S3.
  The acceptance tests are not written: they come with step S0.
- Asked by the person on 2027-01-02: today's use stays the default, under one's own account; a second mode, for a server or a company, runs agentbus
  as a system service with a dedicated account. Every Linux, systemd first; macOS; Windows through WSL. An agent may work on another machine.
- Base: origin/dev `44593faa`, with PR 1456 at `236f0945` and PR 1487 (both open). **[code]** was read there, **[probe]** is §10.
- It builds on [the native broker](2026-12-23-native-broker-design.md) ("broker §n"), external agents (PR 1487, "external §n") and
  [remote nodes](2026-12-31-remote-nodes-design.md).

## 1. The short version

| Mode | Who runs what | Can an agent give a yes in the person's place? | For |
|---|---|---|---|
| **classic** (default) | everything in the person's own session, as today | one that sets out to deceive can | one's own machine |
| **simple** | one account, `agentbus`, runs the broker and the agents | not by asking the broker; it still can by editing the project's file | a server that is one's own |
| **secure** | `agentbus` keeps the data, `agentbus-team` runs the agents | **no** | several people, a company |

- In simple and secure, called **service modes** here, people keep their own accounts, and a yes is proven by the uid that the kernel gives.
- **They are one design.** The same rule in the broker, the same paths, the same start, the same commands. Secure adds one account and changes the owner of one
  directory. So the third mode costs an install option, not a third branch in the code.
- **Classic does not change.** Nothing below applies to it, and nobody leaves it without asking.
- **Two processes to start**, whatever starts them. systemd, OpenRC, runit and launchd each get a short file; for any other, agentbus prints the two command lines.
- **A remote agent** comes in with a pass, over SSH, in the three modes.

Words used below: a **person** is a human's login account allowed to use the installation; the **team** is every agent, with what runs them (the holder, the
dispatcher, the missions); the **keeper** is the broker with its files. In simple, the keeper and the team are the same account.

## 2. The modes, and what each one protects

| | classic | simple | secure |
|---|---|---|---|
| An agent asks the broker for a yes | refused, judged from its ancestry (broker §3.3) | refused, by its uid | refused, by its uid |
| An agent hides where it comes from, then asks | **may pass** | refused | refused |
| An agent edits the project's file | **possible** | **possible** | refused by the system |
| An agent reads the person's own files (`~/.ssh`, mail, other projects) | **possible**, but for the client's own rules | refused, where the home is closed | the same |
| An agent reads or stops another agent | possible | possible | possible |
| Another account of the machine | refused | refused | refused |
| Survives a sign-out and a reboot | with linger | yes | yes |
| To install | nothing | root, once | root, once |

In this table an agent is one of the team. An agent that a person starts under their own account is another matter in every mode (§3).

`server check`, `server install` and busmon's Health each say the bold line of their mode in plain words. For simple: *an agent can still change the project's file, and so forge a yes. `secure` closes that.*

- **From one to another:** `sudo agentbus server install --secure` on a simple installation makes the second account, stops the team, gives it its directory, and starts
  again. The data does not move. `--simple` goes back. From classic, a project is moved by `server adopt` (§8).
- **Choosing:** `server install` has no silent default. It asks, with secure proposed first, and a script must name `--simple` or `--secure`.

Not taken:

- **The broker alone under its own account, the agents staying with the person.** It comes to mind first, and it is a trap: **weaker than classic**. Agents and person
  would have the same uid, and the broker could no longer read their variables or executable, by which PR 1456 tells an agent **[probe]**. `CAP_SYS_PTRACE` would give them back, with every process of the machine.
- **One account per agent.** The person found it too heavy (2026-12-05).

## 3. Who may do what

| Who | Proven by | Reads | Writes |
|---|---|---|---|
| a person | uid in the group `agentbus-people`, not the team's nor the keeper's | every project of the installation | all, the person's own records included (`bus.PersonOnly`) |
| the team | uid of `agentbus-team`; of `agentbus` in simple | every project | all but `bus.PersonOnly`, a restore, a deletion, `external add` |
| an external agent | its pass (external §4) | its projects | external §5's list |
| root | | | installs, updates, removes. The broker does not take a yes from it |
| anybody else | | nothing: the socket's directory refuses **[probe]** | nothing |

- **The rule is the broker's**, at each request, where PR 1456 put it (`server.personal`). In a service mode the uid replaces the ancestry. It is one rule for simple and secure: *the keeper's and the team's uid are never a person's.*
- **What is left of the ancestry check.** A person may still start `claude` in their own terminal, under their own uid. The broker refuses a yes when a program in the ancestry is
  an agent's client, or when `sshd` itself asks (a tunnel). It reads that from the command line, which another account can read **[probe]** but which a program can
  rewrite. So this part is best effort, and the rule to give people is: *in a service mode, agents run in the team, or with a pass.* busmon and agentbus also check their own variables, as today.
- **Inside the team nothing changes**: one agent can still speak as another to the same degree as today. Reviews keep their current value.
- Each record of a person's act gains `by`, the login name that the broker read from the uid. Additive. With one person it changes nothing; with several the audit tells who.
- The group is read from the system at each yes, not at start: taking somebody out of it counts at once for a yes. Their open connections end at the next request.

| Input that names the caller | Who can write it | Holds? |
|---|---|---|
| uid of the peer (`SO_PEERCRED`, `LOCAL_PEERCRED`) | the kernel | yes |
| membership of `agentbus-people` | root | yes |
| pid and its ancestors | the kernel | yes, where `/proc` shows them: with `hidepid`, a yes is refused and the message says why |
| command line of an ancestor | that process | no: best effort only |
| `AGENT_BUS_AGENT`, `from` | anybody | no: never used for a right |

## 4. Where things are

The paths are the same in simple and secure. In simple, the *account* `agentbus` owns what belongs to `agentbus-team` here; the directories keep their names, so changing mode moves no file.

| | Linux | Owner, mode |
|---|---|---|
| binaries | `/usr/local/bin/agentbus`, `busmon` | root 0755: an agent cannot replace what the broker runs |
| settings of the installation | `/etc/agentbus/config.toml` | root 0644, no secret in it |
| projects, `externals.json` | `/var/lib/agentbus/` | `agentbus` 0700 |
| the socket | `/run/agentbus/broker.sock` | directory `agentbus:agentbus` 0750, socket 0660 |
| the team's home: clients' sign-ins, settings, clones, worktrees, logs | `/var/lib/agentbus-team/` | `agentbus-team` 0700, but for what §6 opens |
| backups | `/var/lib/agentbus/backups/` | `agentbus` 0700 |

- The group `agentbus` opens the socket and nothing else. The team and the people are in it. `agentbus-people` says who is a person.
- macOS: the same under `/Library/Application Support/agentbus` and `/var/run/agentbus`, with the 103 bytes of a socket's path kept in mind.
- **How a program finds the broker:** `broker.address` in its environment, then its own `config.toml`, then `/etc/agentbus/config.toml`, then the person's own directory as today.
  Broker §8 reserved that setting. Today a project is found by its *file* (`bus/nativehost.go`), which nobody but the keeper sees here: with an address set, the
  broker is asked instead, as external §4 already plans for a pass.
- A person may have both modes on one machine. A project name present in both is refused with both places named; agentbus never picks one.

## 5. Starting, on every system

Two processes, in the foreground, that log on stderr and end on SIGTERM:

| | Runs as | Command |
|---|---|---|
| the keeper | `agentbus` | `agentbus broker run` |
| the team | `agentbus-team` (`agentbus` in simple) | `agentbus server team`: starts each project's services and keeps them |

The same static binary serves every distribution, glibc or musl: it builds without cgo today **[probe]**. So only the file that starts it differs.

| System | How it is known | What is written | The team's services |
|---|---|---|---|
| **systemd** (default) | `/run/systemd/system` | `agentbus-broker.service`, a system unit. For the team: no unit, but `loginctl enable-linger agentbus-team` | today's **user units, unchanged**, in the team's own user manager |
| OpenRC (Alpine, Gentoo) | `/run/openrc` | two scripts in `/etc/init.d`, `supervisor=supervise-daemon`, `command_user` | our supervisor |
| runit (Void, Artix) | `/run/runit` | two directories in `/etc/sv`, each a `run` with `chpst -u` and a `log/run` | our supervisor |
| launchd (macOS) | `darwin` | two plists in `/Library/LaunchDaemons`, `UserName` set | our supervisor |
| s6, dinit, SysV, a container, anything else | none of the above | nothing: `agentbus server install --print` gives the accounts, the directories, the two command lines and their order, to paste into one's own file | our supervisor |
| WSL | `/proc/sys/kernel/osrelease` names Microsoft | the row of the init that runs there | as that row |

- **"Our supervisor" exists**: it is `services.manager = none` (`holder/supervised.go`), with the same restart rules as the units. `agentbus server team` holds it in the foreground.
- **Why linger and not a second system unit:** the holder gives each agent its own limits through the user manager (`systemd-run --user`, resource-limits §12). A system unit would need that written again.
- **What is lost without systemd:** the cgroup limits per agent and their `OOMPolicy`. The time and memory limits of `agentbus run --cap` remain. `server check` says so in one line.
- The broker's unit is closed down: `NoNewPrivileges`, `ProtectSystem=strict`, `ProtectHome`, `PrivateTmp`, `StateDirectory=agentbus`, `RuntimeDirectory=agentbus`. Not
  `PrivateUsers` or `ProtectProc`: it must read the uid and the ancestry of who asks.
- `After=`, never `Requires=`: a broker that restarts does not stop the team (broker §3.1).
- **WSL.** Recent Ubuntu has systemd by default, others need `[boot] systemd=true` in `/etc/wsl.conf` (WSL 0.67.6 or later). Microsoft says that a service does **not** keep the WSL
  instance alive: closing the last window may stop the team. So a service mode on WSL is for trying it, and `server check` says it. `/mnt/c` stays refused for data.
- **macOS comes last, after a trial.** Apple's support calls such accounts brittle: they can vanish with a system reinstall or a migration, and a daemon under one runs in a mixed
  context. Whether `claude` can sign in there, where it may need a Keychain, is not known. On a Mac, classic is the answer until that is tried.

## 6. What a person does, day to day

A person signs in to the server with their own account, often over SSH, and runs `busmon`. Three things cross from their account to the team's:

1. **The bus**: through the socket. Nothing to add.
2. **Commands that act on the team**: start a project, restart a service, change a setting, drain. `agentbus` runs itself again as the team, through `sudo -u agentbus-team`
   (or `doas`), with one rule that the install writes: group `agentbus-people`, that account, that binary, no password. From the person to the team only, never the other way:
   the team's account is in no rule. A yes sent that way by mistake has the team's uid, and is refused.
3. **Terminals**: `attach` and busmon's preview. The holder today refuses another uid (`holder/peer.go`, `CheckSameUser`) and lives in a 0700 directory. It gets a second socket, in `/run/agentbus-team/`, for
   the group `agentbus-people`, with the same frames. The rule that a process inside an agent's terminal may not type stays.

**busmon's own reads of the machine are listed** in [its file by file list](2027-01-02-server-mode-busmon-files.md) (S0): 31 kinds of access, none of which has to disappear. 8 stay the person's, 8 need a
folder that people may read, 12 go through point 2, 2 through point 3, 1 leaves with Redis. What the person would notice is in its §4. Nothing secret is opened: the clients' sign-ins stay 0600.

**busmon runs nothing that the team wrote.** The person's uid being the yes, a program started as the person from a file of the team would hold it: git's configuration in a repository, `backup.after_command`. So git and
backups run as the team, and git's refusal of another account's repository is never lifted (the list's §2).

**Signing the clients in** is done once, by a person: `agentbus server login claude` opens the client as the team. Whether a subscription may serve a shared account is for each client's own terms:
not checked here, to be read before a company does it.

**Git.** The team has its own clones under its home, and the GitHub access that the person gives it: their own token, or one of a dedicated account. agentbus imposes neither.

## 7. Agents on another machine

| Case | In a service mode |
|---|---|
| an agent works elsewhere and takes part in the project | a pass and an SSH link (external §6). The **keeper's** account holds the link and its SSH key, out of the team's reach in secure. That agent is never a person, whatever its account there |
| a person allows it | `agentbus external add kimi --ssh me@box`: a person's act, by the uid. The pass is handed over with the person's own SSH |
| the team is on the server, the agent on a person's laptop | the same pass, `ssh -N -L` from the laptop (external §6) |
| tests sent to another machine | `[nodes.<name>]` as today, in the team's settings. Still no access to the bus |
| agents that agentbus itself starts elsewhere (remote-nodes, step A) | still not decided, and not decided here. Nothing in this spec stands in its way: it would use a pass |
| a person who is elsewhere | signs in to the server over SSH and runs busmon there: their uid, so their yes counts. A tunnel to the socket gives no yes (§3) |

So there is one way in for what is not on the machine, and the mode changes only who holds the link. It needs external's step E3, which is not built.

## 8. Commands

| | |
|---|---|
| `sudo agentbus server install [--simple\|--secure]` | asks for the mode, shows what it will make (accounts, directories, files, the sudo rule), asks once, does it, starts both, runs `check`. Again on an installed machine: only what differs. `--print` changes nothing |
| `sudo agentbus server people add\|remove <login>` | who is a person. The one who ran `install` with sudo is proposed first |
| `agentbus server check` | each line of §4 and §5 as found, with the command that repairs it |
| `agentbus server adopt <project>` | moves a project from a person's own broker: stops it, backup, restore in the server's, checks the counts, and keeps the old file aside. Nothing is ever moved without this command |
| `sudo agentbus server remove` | stops and removes the files it wrote. Data and accounts stay, and it says where |
| `sudo agentbus update` | the binaries belong to root, so the update does too. The automatic updater is off in this mode |

Every command refuses inside an agent. In busmon: one line in Health, `mode: secure, you are a person`. No setting turns the mode on from busmon: it takes root.

## 9. Order of work

Nothing starts before PR 1456 and PR 1487 are merged and Redis is removed: this touches the same lines, and the service modes have the native broker only.

| Step | What | Done when |
|---|---|---|
| S0 | busmon's list: done, to be reviewed. Left: the same for `agentbus`, of every file that its commands read or write directly, and its way (§6). A document, and the acceptance tests | the person has seen what busmon would lose |
| S1 | the broker serves another account: §3's rule, the two directories, `broker.address`, `by` | with real accounts in a container, in simple and in secure: a person's yes passes, the team's is refused, a stranger does not connect |
| S2 | `server install`, `check`, `people`, `remove` on systemd; the team by linger; the sudo rule; simple to secure and back | a fresh Debian and a fresh Fedora run a project after a reboot, nobody signed in |
| S3a | settings in two, the person's and the team's, in classic where both are one file | classic's suite, unchanged |
| S3b, S3c | busmon across accounts; then terminals and attachments | a day's work on the server, from a person's account |
| S4 | `adopt`, `update` | a real project moved, and back |
| S5 | OpenRC and runit, `--print` | the same as S2 on Alpine and Void |
| S6 | remote agents (after external E3) | external E3's own test, the broker being under `agentbus` |
| stop | | |
| later | macOS, after a trial; people with different rights; a yes confirmed by a security key | the person asks |

**Tests that decide** (S1, requests written by hand, not through the CLI)

| Case | Wanted |
|---|---|
| each `PersonOnly` record, as a person, the team, root, the keeper | taken from the person alone, in an `apply`, an `ack`'s change, a `create` and a restore |
| the team opens `/var/lib/agentbus/*.db`, `externals.json`, the SSH key | secure: refused by the system. Simple: it can, and `server check` says so |
| the team runs `sudo`, in any form | refused |
| a program named in each file that the team can write (git's configuration, `config.toml`, a link) | never runs under a person's uid |
| a person removed from the group, connection open | the next request is refused |
| a person's yes under `claude`; through `ssh -L`; with `hidepid=2` | refused, each with its reason |
| a yes through the command of §6, point 2 | refused: the team's uid |
| simple, then `--secure`, then `--simple`, with a project at work | no message lost, the clients still signed in, each file's owner as §4 says |
| classic, the whole suite | not one difference |

## 10. What was tried, 2027-01-02

In a cloud container (Linux, systemd 255 not running as init), three throwaway accounts and a socket of a few lines of Python, not the real broker:

| | Result |
|---|---|
| uid of the peer, for the team and for a person | right for both |
| a process of another account: `stat`, `status`, `cmdline`, `cgroup` | readable |
| the same: `environ`, `exe` | permission denied |
| an account outside the group connects | permission denied |
| the team opens the project's file | permission denied |
| `CGO_ENABLED=0 go build ./cmd/agentbus` | builds, statically linked |

**Not tried:** how OpenRC and runit are recognised (§5, from memory), linger for an account without a login shell, any init but by reading its documentation, macOS, WSL, Alpine, the clients' sign-in under the team's account, SELinux.

Read: Apple developer forums 856568 (role accounts), Microsoft Learn "Use systemd with WSL", `supervise-daemon(8)`.

## 11. For the person to decide

Decided on 2027-01-02: three modes, classic, simple and secure.

Still open, each with what is proposed. None stops S0.

1. **Several people on one installation:** all with the same rights at first, each named in the audit.
2. **Order of systems:** systemd, then OpenRC and runit, then macOS after a trial.
3. **When:** after Redis is removed; S0 alone can be done before.
