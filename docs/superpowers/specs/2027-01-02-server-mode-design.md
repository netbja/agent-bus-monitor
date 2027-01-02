# Three modes: classic, simple, secure

- Status: **r4, approved by the person on 2027-01-02**, its three questions answered yes (§11). r5 answers the review of PR 1501: the same modes and rights, other owners in simple (§4), deletion and restore (§6), the change of mode (§16). Nothing is built, and nothing is built before §9's three conditions.
- **Agreed by the person on 2027-01-02:** three modes, classic (default), simple and secure, secure proposed first on a server; the same rights for every person at first, each named in the audit; the order of systems (§5);
  S0 at once.
- r4 answers the person's review, points A to G: **§12 is the grid**, one line for each point: covered, to fix now, later, or advised against. New: §6's door in place of `sudo`, §13 trust, §14 secrets, §15 failures, §16 change of mode, §17 Health.
- Asked by the person on 2027-01-02: today's use stays the default, under one's own account; a second mode, for a server or a company, runs agentbus
  as a system service with a dedicated account. Every Linux, systemd first; macOS; Windows through WSL. An agent may work on another machine.
- Base: origin/dev `44593faa`, with PR 1456 at `43ded4dd` and PR 1487 (both open). **[code]** was read there, **[probe]** is §10.
- It builds on [the native broker](2026-12-23-native-broker-design.md) ("broker §n"), external agents (PR 1487, "external §n") and
  [remote nodes](2026-12-31-remote-nodes-design.md).

## 1. The short version

| Mode | Who runs what | Can an agent give a yes in the person's place? | For |
|---|---|---|---|
| **classic** (default) | everything in the person's own session, as today | one that sets out to deceive can | one's own machine |
| **simple** | one account, `agentbus-team`, runs the broker and the agents | not by asking the broker; it still can by editing the project's file | a server that is one's own |
| **secure** | `agentbus-team` runs the agents, as in simple; a second account, `agentbus`, keeps the data | **no** | several people, a company |

- In simple and secure, called **service modes** here, people keep their own accounts, and a yes is proven by the uid that the kernel gives.
- **They are one design.** The same rule in the broker, the same paths, the same start, the same commands. Secure adds one account, which takes one
  directory. So the third mode costs an install option, not a third branch in the code.
- **Classic does not change.** Nothing below applies to it, but for one repair that it gains (§15, first row), and nobody leaves it without asking.
- **No `sudo` from day to day.** A person reaches the team by a socket that knows them by their uid and offers a closed list of acts (§6). root is for installing, updating and changing mode.
- **Two processes to start**, whatever starts them. systemd, OpenRC, runit and launchd each get a short file; for any other, agentbus prints the two command lines.
- **A remote agent** comes in with a pass, over SSH, in the three modes.

Words used below: a **person** is a human's login account allowed to use the installation; the **team** is every agent, with what runs them (the holder, the
dispatcher, the missions); the **keeper** is the broker with its files. In simple, both are the account `agentbus-team`.

**No agent ever runs as `agentbus`**, in any mode, at any time. What an account has run once may have left something that starts later under it: a cron or `at` job, a user unit, a line in `.ssh/config`. So secure does not promote the account that ran
the agents: it adds one that never did.

## 2. The modes, and what each one protects

| | classic | simple | secure |
|---|---|---|---|
| An agent asks the broker for a yes | refused, judged from its ancestry (broker §3.3) | refused, by its uid | refused, by its uid |
| An agent hides where it comes from, then asks | **may pass** | refused | refused |
| An agent edits the project's file | **possible** | **possible** | refused by the system |
| An agent reads the person's own files (`~/.ssh`, mail, other projects) | **possible**, but for the client's own rules | refused, where the home is closed | the same |
| An agent reads, stops or speaks for another agent | possible | possible | possible |
| An agent writes a reviewer's verdict | possible | possible | possible (§13) |
| Another account of the machine | refused | refused | refused |
| The services survive a sign-out and a reboot | with linger | yes | yes |
| The agents come back after a reboot | after a crash, as today; after a planned one, a person says so | yes (§15) | yes (§15) |
| One project is kept from another | no | no | no (§13) |
| To install | nothing | root, once | root, once |

In this table an agent is one of the team. An agent that a person starts under their own account is another matter in every mode (§3).

`server check`, `server install` and busmon's Health each say the bold line of their mode in plain words. For simple: *an agent can still change the project's file, and so forge a yes. `secure` closes that.*

- **From one to another:** `sudo agentbus server install --secure` on a simple installation adds the keeper's account and moves the data to it; the team stays where it is; `--simple` goes back, with a warning. Both are §16. From classic, a project is moved by `server adopt` (§8).
- **Choosing:** `server install` has no silent default. It asks, with secure proposed first, and a script must name `--simple` or `--secure`.

Not taken:

- **The broker alone under its own account, the agents staying with the person.** It comes to mind first, and it is a trap: **weaker than classic**. Agents and person
  would have the same uid, and the broker could no longer read their variables or executable, by which PR 1456 tells an agent **[probe]**. `CAP_SYS_PTRACE` would give them back, with every process of the machine.
- **One account per agent.** The person found it too heavy (2026-12-05).

## 3. Who may do what

| Who | Proven by | Reads | Writes |
|---|---|---|---|
| a person | uid listed in `/etc/agentbus/people`, never the team's nor the keeper's | every project of the installation | all, the person's own records included (`bus.PersonOnly`) |
| the team | uid of `agentbus-team`, in both modes | every project | all but `bus.PersonOnly`, a restore, a deletion, `external add` |
| an external agent | its pass (external §4) | its projects | external §5's list |
| root | | | installs, updates, removes. The broker does not take a yes from it |
| anybody else | | nothing: the socket's directory refuses **[probe]** | nothing |

- **The rule is the broker's**, at each request, where PR 1456 put it (`server.personal`). In a service mode the uid replaces the ancestry. It is one rule for simple and secure: *the keeper's and the team's uid are never a person's.*
- **What is left of the ancestry check.** A person may still start `claude` in their own terminal, under their own uid. The broker refuses a yes when a program in the ancestry is
  an agent's client, or when `sshd` itself asks (a tunnel). It reads that from the command line, which another account can read **[probe]** but which a program can
  rewrite. So this part is best effort, and the rule to give people is: *in a service mode, agents run in the team, or with a pass.* busmon and agentbus also check their own variables, as today.
- **Inside the team nothing changes**: one agent can still speak as another to the same degree as today. Reviews keep their current value.
- Each record that is a person's alone gains **`person`**, the login that the broker took from the uid. It stands beside the value, the map or the entry in what the broker answers, never inside what the client wrote, whose own `by` stays what it is: a word of the client's.
  Additive. With one person it changes nothing; with several the audit tells who.
- **The list of people is a file of root's**, `/etc/agentbus/people`: one line each, uid and login, written by `server people add`. r3 took the members of a group. That would have failed in a company: a static Go binary reads `/etc/group` only,
  not LDAP or SSSD, and a group taken from the process itself stays true until its owner signs out. The groups only open the sockets; the file says who is a person. It is read again when it changes, and taking somebody out counts at their
  next request, connection open or not. `server check` names a uid that no longer has the login written beside it.
- **Ready for roles, without them.** One function answers every question of right: `may(uid, action, project)`, with four actions, **view, operate, approve, administer**. Each request of the broker and each act of the door carries one of the four.
  Today it answers yes to the four for whoever is in the file. Later a third column, `viewer`, `operator`, `approver` or `admin`, and a fourth, the projects, change that function and that file, not the protocol. Nothing else is built for it now: no
  role, no setting, no page. A test fails when a request or an act has no action written beside it.

| Input that names the caller | Who can write it | Holds? |
|---|---|---|
| uid of the peer (`SO_PEERCRED`, `LOCAL_PEERCRED`) | the kernel | yes |
| `/etc/agentbus/people` | root | yes |
| pid and its ancestors | the kernel | yes, where `/proc` shows them: with `hidepid`, a yes is refused and the message says why |
| command line of an ancestor | that process | no: best effort only |
| `AGENT_BUS_AGENT`, `from` | anybody | no: never used for a right |

## 4. Where things are

The paths are the same in simple and secure. In simple, `agentbus-team` owns what belongs to the *account* `agentbus` here, and that account does not exist. The *group* `agentbus` exists in both: it opens the bus's socket.

| | Linux | Owner, mode |
|---|---|---|
| binaries | `/usr/local/bin/agentbus`, `busmon` | root 0755: an agent cannot replace what the broker runs |
| settings of the installation | `/etc/agentbus/config.toml` | root 0644, no secret in it. A `[server]` table: `mode`, `socket`, `keeper_uid`, `team_uid`. Its presence is what makes an installation |
| who is a person | `/etc/agentbus/people` | root 0644 |
| projects (`broker/<p>.db`), `externals.json` | `/var/lib/agentbus/` | `agentbus` 0700 |
| the bus's socket | `/run/agentbus/broker.sock` | directory `agentbus:agentbus` 0750, socket 0660. Apart from the data: today both share one directory |
| the team's door | `/run/agentbus-team/door.sock` | directory `agentbus-team:agentbus-people` 2750, socket 0660 |
| the team's home: clients' sign-ins, settings, clones, worktrees, logs | `/var/lib/agentbus-team/` | `agentbus-team` 0700, but for what §6 opens. Its copies of settings and history are there too |
| backups of the projects | `/var/lib/agentbus/backups/` | `agentbus` 0700, **made by the keeper itself** ([why](2027-01-02-server-mode-agentbus-files.md#4-what-r3-had-missed-backups)) |

- The group `agentbus` opens the bus's socket and nothing else; the team and the people are in it. The group `agentbus-people` opens the door and what people may read; the team is not in it, and its directory's setgid bit gives the group to the socket **[probe]**.
- **Each side checks the other.** A client refuses a broker that does not run under the keeper's uid named in `/etc/agentbus/config.toml`, and a door that is not the team's. Today `broker/client` wants its own uid there.
- macOS: the same under `/Library/Application Support/agentbus` and `/var/run/agentbus`, with the 103 bytes of a socket's path kept in mind.
- **How a program finds the broker:** `broker.address` in its environment, then its own `config.toml`, then `/etc/agentbus/config.toml`, then the person's own directory as today.
  Broker §8 reserved that setting. Today a project is found by its *file* (`bus/nativehost.go`), which nobody but the keeper sees here: with an address set, the
  broker is asked instead, as external §4 already plans for a pass.
- A person may have both modes on one machine. A project name present in both is refused with both places named; agentbus never picks one.

## 5. Starting, on every system

Two processes, in the foreground, that log on stderr and end on SIGTERM:

Order, agreed: **systemd first, and solid**; then OpenRC and runit; then macOS after a trial. WSL is kept, with its limits written below.

| | Runs as | Command |
|---|---|---|
| the keeper | `agentbus` (`agentbus-team` in simple) | `agentbus broker run` |
| the team | `agentbus-team` | `agentbus server team`: opens the door (§6), starts each project's services and keeps them |

The same static binary serves every distribution, glibc or musl: it builds without cgo today **[probe]**. So only the file that starts it differs.

| System | How it is known | What is written | The team's services |
|---|---|---|---|
| **systemd** (default) | `/run/systemd/system` | `agentbus-broker.service`, a system unit. For the team: `loginctl enable-linger agentbus-team`, and a user unit for `server team` | today's **user units, unchanged**, in the team's own user manager. It works for an account without a login shell **[probe]** |
| OpenRC (Alpine, Gentoo) | `/run/openrc` | two scripts in `/etc/init.d`, `supervisor=supervise-daemon`, `command_user` | our supervisor |
| runit (Void, Artix) | `/run/runit` | two directories in `/etc/sv`, each a `run` with `chpst -u` and a `log/run` | our supervisor |
| launchd (macOS) | `darwin` | two plists in `/Library/LaunchDaemons`, `UserName` set | our supervisor |
| s6, dinit, SysV, a container, anything else | none of the above | nothing: `agentbus server install --print` gives the accounts, the directories, the two command lines and their order, to paste into one's own file | our supervisor |
| WSL | `/proc/sys/kernel/osrelease` names Microsoft | the row of the init that runs there | as that row |

- **"Our supervisor" exists**: it is `services.manager = none` (`holder/supervised.go`), with the same restart rules as the units. `agentbus server team` holds it in the foreground.
- **Why linger and not a second system unit:** the holder gives each agent its own limits through the user manager (`systemd-run --user`, resource-limits §12). A system unit would need that written again.
- **What is lost without systemd:** the cgroup limits per agent and their `OOMPolicy`. The time and memory limits of `agentbus run --cap` remain. `server check` says so in one line.
- The broker's unit in secure, `User=agentbus-team` in simple, as tried on Ubuntu 24.04 and Fedora 45 (§10):

  ```ini
  [Service]
  User=agentbus
  Group=agentbus
  ExecStart=/usr/local/bin/agentbus broker run
  Restart=on-failure
  StateDirectory=agentbus
  StateDirectoryMode=0700
  RuntimeDirectory=agentbus
  RuntimeDirectoryMode=0750
  RuntimeDirectoryPreserve=restart
  UMask=0077
  NoNewPrivileges=yes
  CapabilityBoundingSet=
  ProtectSystem=strict
  ProtectHome=yes
  PrivateTmp=yes
  PrivateDevices=yes
  ProtectKernelTunables=yes
  ProtectControlGroups=yes
  RestrictAddressFamilies=AF_UNIX AF_INET AF_INET6
  RestrictNamespaces=yes
  LockPersonality=yes
  MemoryDenyWriteExecute=yes
  SystemCallArchitectures=native
  SystemCallFilter=@system-service
  ```

  Not `PrivateUsers` or `ProtectProc`: it must read the uid and the ancestry of who asks.
- **The umask alone is not enough**: with 0077 a socket is born 0700 and the group is shut out **[probe]**. So the broker sets 0660 on it after `bind`, and the directory's 0750 covers the moment between the two. The files keep the umask's 0600.
- **The team waits for the broker, without depending on it.** A user unit cannot name a system unit. The install writes `/etc/systemd/system/user@<uid>.service.d/agentbus.conf` with `After=` and `Wants=agentbus-broker.service`: the order was right after a
  reboot **[probe]**. It is a comfort, not a guarantee: a broker that is *started* is not yet *ready*, and the other inits have no such line. §15's first row is the real repair.
- `After=`, never `Requires=`: a broker that restarts or stops does not stop the team **[probe]**.
- **WSL.** Recent Ubuntu has systemd by default, others need `[boot] systemd=true` in `/etc/wsl.conf` (WSL 0.67.6 or later). Microsoft says that a service does **not** keep the WSL
  instance alive: closing the last window may stop the team. So a service mode on WSL is for trying it, and `server check` says it. `/mnt/c` stays refused for data.
- **macOS comes last, after a trial.** Apple's support calls such accounts brittle: they can vanish with a system reinstall or a migration, and a daemon under one runs in a mixed
  context. Whether `claude` can sign in there, where it may need a Keychain, is not known. On a Mac, classic is the answer until that is tried.

## 6. What a person does, day to day

A person signs in to the server with their own account, often over SSH, and runs `busmon`. Three things cross from their account to the team's:

1. **The bus**: through the socket. Nothing to add.
2. **Acts on the team**: start a project, restart a service, change a setting, drain. They go through **the team's door**, below.
3. **Terminals**: `attach` and busmon's preview. They go through the same door, with the holder's own frames. The holder keeps refusing any other uid on its own socket (`holder/peer.go`), and its rule that a process inside an agent's terminal
   may not type stays.

**The door, in place of `sudo`.** r3 had one rule, `NOPASSWD`, for `agentbus` as the team. Its defect is its width: that binary can run almost anything (`run -- …`, `quota --then`, `backup.after_command`), so the rule amounted to a shell as the team, and its
wildcards cannot express less. The terminals need a socket anyway. So that socket serves both:

- `agentbus server team`, already needed to start the team, listens on `/run/agentbus-team/door.sock`. The kernel gives the caller's uid, `may()` answers (§3).
- **A closed list of acts**, each with its action and typed arguments; never a command line, a program's name or a path to open:

  | Action | Acts |
  |---|---|
  | view | `facts` (projects, services, quotas, trust, run state), `git` (worktrees, diff, tags), `log`, `look` at a terminal |
  | operate | `start`, `stop`, `restart`, `suspend`, `resume`, `drain`, `set` a setting, `attach`, `attachment-add`, `memory`, `login` |
  | approve | **none**. A yes goes to the broker and nowhere else |
  | administer | `project-create`, `project-clean`, `notify-target` |

- **What changes the keeper does not go through the door.** The door is the team, and the broker refuses the team a deletion, a restore, a pass for an external agent (§3). `agentbus` or busmon, run by the person, asks the broker for those on **the person's own connection**, where the kernel
  names them: that is the whole authentication, and the broker writes it in the audit. To delete a project: (1) the door's `stop`; (2) the person's own `delete` to the broker, which refuses while something still uses the project; (3) the door's `project-clean`, which removes the team's files of
  that project, and first asks the broker itself: it refuses while the project is there. So an agent that calls `project-clean` deletes nothing that is alive. Cut after (2), the same command finishes it, and `server check` names the files left.
- Each act but view is a line of the audit, with the person's name. An unknown act is refused and named.
- **A person types what they type today**: `agentbus restart` sees the mode and asks the door. In classic, there is no door and nothing changes.
- **If an agent takes the door's place**, which it can, being the team: it can lie in an answer or keep what a person types in a terminal. It gains no yes. What it returns is shown as text, through the filter that `attach` has already (`holder/filter.go`).

| Other ways | Why not |
|---|---|
| `sudo` with one exact command and the same closed list | as sound, if the list is the same. But it adds a program that Alpine and others lack, a rule to keep right on each system, and a start of process for each request. Kept as the fallback if the door fails its tests |
| the **broker** runs the acts | it has the keeper's uid, not the team's: it would need root or a setuid program to become the team, and the one process that must stay narrow would start programs |
| the request as a **record on the bus**, done by the team | the cheapest, and it was close. But nothing would work when the broker is down, which is when a person wants to restart things; a token for notifications would be stored in the bus; and terminals would still need their socket |
| polkit, a D-Bus service | systemd's world only |

**busmon's own reads of the machine are listed** in [its file by file list](2027-01-02-server-mode-busmon-files.md) (S0): 31 kinds of access, none of which has to disappear. 8 stay the person's, 8 need a
folder that people may read, 11 go through point 2, 2 through point 3, 1 is asked of the broker, 1 leaves with Redis. [agentbus's own commands](2027-01-02-server-mode-agentbus-files.md) are listed too: most are typed by agents and change nothing. What the person would notice is in its §4. Nothing secret is opened: the clients' sign-ins stay 0600.

**busmon runs nothing that the team wrote.** The person's uid being the yes, a program started as the person from a file of the team would hold it: git's configuration in a repository, `backup.after_command`. So git and
backups run as the team, and git's refusal of another account's repository is never lifted (the list's §2).

**Signing the clients in** is done once, by a person: `agentbus server login claude` opens the client in a terminal of the team, through the door. Whether a subscription may serve a shared account is for each client's own terms:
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
| `sudo agentbus server install [--simple\|--secure]` | asks for the mode, shows what it will make (accounts, directories, files), asks once, does it, starts both, runs `check`. Again on an installed machine: only what differs. `--print` changes nothing |
| `sudo agentbus server people add\|remove <login>` | who is a person. The one who ran `install` with sudo is proposed first |
| `agentbus server check` | each line of §4, §5 and §14 as found, with the command that repairs it. It shows names, owners, modes and ages, never a secret |
| `sudo agentbus server adopt <project>` | moves a project from a person's own broker (its earlier approvals are marked unchecked, §16): stops it, backup, restore in the server's, checks the counts, and keeps the old file aside. Nothing is ever moved without this command |
| `sudo agentbus server remove` | stops and removes the files it wrote. Data and accounts stay, and it says where |
| `sudo agentbus server rollback` | ends a change of mode that was cut, by going back (§16) |
| `sudo agentbus update` | the binaries belong to root, so the update does too. The automatic updater is off in this mode |

Every command refuses inside an agent. In busmon: §17. No setting turns the mode on from busmon: it takes root.

## 9. Order of work

**No S1 before three things**, the person's rule: PR 1456 merged (done on 2027-01-02), PR 1487 merged, and Redis entirely removed.

| Step | What | Done when |
|---|---|---|
| S0 | the two lists, and S1's acceptance tests (below): **done** | the person has approved r4: done |
| S1a | the repairs that serve classic too: waiting for the broker costs no try (§15) | a team started 10 min before its broker works, in classic |
| S1b | the broker serves another account: §3's rule and `may()`, the two directories, the keeper's uid at the client, `person` | with real accounts in a container, in simple and in secure: a person's yes passes, the team's is refused, a stranger does not connect |
| S2a | `server install`, `check`, `people`, `remove` on systemd; the keeper's own backups; the door, with start, stop, restart, facts | Debian, Ubuntu, and Fedora with SELinux enforcing run a project after a reboot, nobody signed in |
| S2b | change of mode, and back (§16) | each of its steps cut by force, and the installation works in one mode or the other |
| S3a | settings in two, the person's and the team's, in classic where both are one file | classic's suite, unchanged |
| S3b, S3c | busmon across accounts, with §17's row; then terminals and attachments | a day's work on the server, from a person's account |
| S4 | `adopt`, `update` | a real project moved, and back |
| S5 | OpenRC and runit, `--print` | the same as S2a on Alpine and Void |
| S6 | remote agents (after external E3) | external E3's own test, the broker being under `agentbus` |
| stop | | |
| later | macOS, after a trial; roles; one account per project; a yes confirmed by a security key | the person asks |

### Acceptance tests

S1's are written: `tests/acceptance/servermode`. They need root on Linux, and touch nothing of the machine: each runs in mounts, processes and control groups of its own, with seven accounts, and speaks to the broker byte for byte, without the command line's own refusals.
A step's tests run when `cmd/agentbus/testdata/servermode-landed` names it, `smWait` for S1a or `smBroker` for S1b, or with `AGENTBUS_ACCEPTANCE=smWait,smBroker`. They were tried on a build made for that and thrown away, and on the wrong builds listed in
[their operator note](../../operator-notes.d/servermode-acceptance.md).

| Case | Wanted |
|---|---|
| each `PersonOnly` record, as a person, the team, root, the keeper | taken from the person alone, in an `apply`, an `ack`'s change and a `create` |
| the team opens the project's file | secure: refused by the system. Simple: it can |
| a person removed from the list, connection open | the next request is refused |
| a person's yes under `claude`; through `ssh -L`; with `hidepid=2` | refused, each with its reason |
| people known by LDAP or SSSD only | recognised, with the static binary |
| a restore, a deletion, by the team | refused, and nothing is lost |
| a file sent to be restored (`part`, `restore`), by a person | simple: taken. **Secure: refused, root alone may**, from S1b on. A person restores the keeper's own copies by name, which S2a brings with the copies: until then secure has no restore but root's |
| somebody in the groups and not in the list; the team, the keeper or root written in the list by mistake | told that they are not in the list; no yes |
| a person's record, read by the team | names the person, whatever the client wrote in it |
| a socket served by another account than the keeper's | agentbus says whose it is, and sends it nothing |
| a project of the same name in the person's own folder | refused, both places named |
| classic | one account served, a yes judged by what runs it, modes as today |
| a service started before its broker, and killed six times (S1a) | it waits, says so, and works once the broker is there |

**Those of S2 to S6 are written at the start of each step**, before its code. They drive screens and commands that do not exist, on real machines that start and restart; written now, they would be guesses nobody can run. What they must show is fixed here:

| Case | Wanted |
|---|---|
| the team runs `sudo`, in any form | refused: no rule names it |
| each act of the door, as a person, the team, a stranger, root; an unknown act; an argument that is a path, an option, a line break | taken from a person alone, and only when well formed |
| an archive changed by the team, then restored by a person | refused, or taken as root with its approvals marked unchecked |
| a program named in each file that the team can write (git's configuration, `config.toml`, a link) | never runs under a person's uid |
| a yes through the door | refused: no such act |
| simple, then `--secure`, then `--simple`, with a project at work; a hard link to the project's file left in the team's home; a process of the team still alive | no message lost, the clients still signed in, each file's owner as §4 says; the link opens nothing; the process is ended first or the change is refused |
| **what an agent left to start later**, planted in simple, then `--secure`, a reboot and a day of the clock: a cron job, an `at` job, a user unit with linger, `.ssh/config`, `.profile` and a program in the keeper's folder; the same through secure, simple, secure | none ever runs as `agentbus`, and none gives a yes |
| a trigger, and a view, put in the project's file in simple, then `--secure`; the same in an archive that root restores | not in the new file: a later write forges nothing |
| an account `agentbus` that is there already, made by somebody else | the change is refused, before anything stops |
| a project deleted by a person, by the team, by a stranger; `project-clean` on a live project; the command cut between its steps, then given again | deleted by the person alone, named in the audit; the live project keeps its files; the second time ends the work |
| the rows of §15 | as §15 says |
| classic, the whole suite | not one difference |
| `server check` on `externals.json`, the links' SSH key, each secret | in simple it says that the agents can read them |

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

**In two virtual machines**, for r4, with the real broker of PR 1456 (`43ded4dd`) in §5's unit, before and after a reboot with nobody signed in. The program does not serve another account yet, so who may connect was tried with a small Python
socket in a directory with the same owner and modes:

| | Ubuntu 24.04, systemd 255 | Fedora 45, systemd 262, SELinux enforcing |
|---|---|---|
| the broker runs in the closed unit | yes | yes, as `unconfined_service_t` |
| refusals by SELinux in the journal | (none installed) | none about agentbus. One, after a reboot, was systemd writing to the probe's own pipe |
| data, run directory, lock | 0700, 0750, 0600 | the same |
| a socket made under `UMask=0077`, then after `chmod` | 0700, then 0660 | the same |
| a person and the team connect; a stranger | uid right; refused | the same |
| the team lists the data | refused | refused |
| linger for `/usr/sbin/nologin`, user unit started | yes | yes |
| after the reboot: the team's unit runs, the broker started before it | yes | yes |
| `systemd-run --user --scope -p MemoryMax=50M` as the team | limit set | limit set |
| broker restarted, then stopped: the team's unit | goes on | goes on |
| broker stopped | `/run/agentbus` is removed: clients must take *no such file* as *not yet* | the same |
| root asks the team's manager with `systemctl --user -M agentbus-team@` | works | **fails**, connection reset. Through `runuser` and `XDG_RUNTIME_DIR` it works on both: the install uses that |
| `systemd-analyze security` | 2.4, "OK" | 2.4, "OK" |

The machines were emulated, so their timings say nothing. **Found with the same program in a container:** started with no broker, `agentbus service run dispatch` gives up at its 5th failure, after about a minute, and ends with code 0: nothing starts it again (§15).

**For r5:** a trigger added to a project's file passes `sqlitebroker.Accept`, and at the next write of an ordinary record it puts a `mergeyes` there (dev at `a1ace34c`).

**Not tried:** Debian (the network here refused its images; its systemd is between the two tried), a client signed in under the team's account, the holder and agents under SELinux, the broker serving two accounts (S1b writes it), a real second machine,
LDAP or SSSD, OpenRC, runit, macOS, WSL. How OpenRC and runit are recognised is from memory.


Read: Apple developer forums 856568 (role accounts), Microsoft Learn "Use systemd with WSL", `supervise-daemon(8)`.

## 11. Decided by the person

Nothing is open. With r4 the person answered yes to these three, on 2027-01-02:

1. **After a planned reboot, the team comes back by itself** in the two service modes, except a project put to sleep or stopped. A planned reboot still waits for a person in classic.
2. **The forge.** An agent that holds a token able to merge can merge on GitHub without asking anybody (§13). `server check` warns, this page says how to close it, and agentbus imposes nothing.
3. **The person's memory with several people.** It stays one for the installation, and the agents read it. `server people add` says so when it adds a second person.

## 12. The review, point by point

**Covered**: exists today or was in r3. **Now**: changed in r4, built in S1 to S4. **Later**: nothing in the way, nothing built. **No**: advised against.

| | Point | Verdict | Why |
|---|---|---|---|
| A | agents under one uid in secure | **Now**, as a plain statement | a second account protects the keeper from the team, not agents from each other. §13 says each thing it does not do |
| A | isolation between projects | **Later** | one team account for each project, by the same `may()` and the same door. Until then: two projects that must not see each other are two machines or two VMs |
| A | one account for each agent | **No** | found too heavy on 2026-12-05 and nothing new: agents share a repository, a cache and a client's sign-in anyway |
| A | what a yes guarantees | **Covered**, its limits **now** written | the keeper proves who gave it and for which head. §13 adds what r3 left out: the forge, and what the team itself checks |
| A | the person's settings, out of the agents' reach | **Later** | 31 keys in the team's file; none gives a yes (§13) |
| A | programs, settings and files the agents control | **Now** | the keeper runs only `ssh`; a person's process runs nothing from the team; what comes from the team is shown as text |
| A | rights by role | `may()` **now**, roles **later** | four actions named at each request cost little today and a great deal afterwards |
| B | a section on secrets | **Now** | §14 |
| B | least privilege, rotation, revocation | **Now**, as a procedure and as checks | each provider revokes in its own way: agentbus cannot do it in their place |
| B | secrets in logs, diagnostics, backups | **Covered** for the most part | backups leave them out, health and history redact known shapes. Now: no value in `server check`, and a test that plants one |
| B | a vault, or systemd's credentials | **No** | the client needs its own file to sign in again, and an agent of the same uid would read it there as well |
| C | the `sudo NOPASSWD` rule | **Now**: removed | too wide (§6) |
| C | the broker, or a local service, does it | a local service, **now** | the door: `server team`, which was needed anyway. The broker: **no** (§6) |
| D | broker restarted, duplicates, retries, full disk, unreadable file | **Covered** by the native broker | §15. Nothing is added to it |
| D | the team starts before the broker | **Now** | a real defect, reproduced, in classic too |
| D | the server restarts | **Now** | services come back, agents did not after a planned one |
| D | remote agent cut off | **Covered** by PR 1487's design, not built (E3) | no second mechanism |
| D | delivery exactly once | **No** | at least once and an id to recognise a repeat is enough; the rest costs a protocol |
| E | explicit modes, umask, sockets, linger, order, SELinux | **Now**, tried | §5, §10 |
| E | an SELinux policy of our own | **Later** | no denial seen; a policy must be kept for each distribution |
| F | backup, check, going back, owners | **Now** | §16 |
| F | what an agent left behind before the change | **Now** (r5) | the keeper is a new account, and its files are written again (§16) |
| F | approvals given in simple | **Now** | marked, never promoted (§16) |
| F | secure to simple | **Now** | a warning and a typed word |
| G | Health, no new tab | **Now** | one row (§17) |
| G | database, services, last backup | **Covered** | `native-broker`, `native-files`, `services`, `backup`, `disk` have their rows |
| — | classic untouched | **Covered** | but for one repair that it gains (§15's first row) |
| — | static binary, no cgo | **Covered** | builds so today; the list of people avoids the one thing that would have needed cgo (§3) |

## 13. Who is trusted, and what a yes is worth

| Who | Trusted for |
|---|---|
| root, the kernel | everything |
| the keeper | the record of what was said and by whom |
| a person | their own yes |
| **the team** | its work, **never its word about a person** |

**What secure does not do.** All the agents share one uid, whatever their provider. So an agent that means harm, or that was led to it by a text it read, can:

- read every secret of the team (§14), and the code of every project;
- change another agent's worktree, stop it, or read its memory;
- write on the bus under another agent's name, and so give a **reviewer's verdict**. The 4-eyes review guards against mistakes, not against a hostile agent;
- change the history archive and the logs, which the team writes. The keeper's own record stays right.

**What a yes guarantees**, in secure: a process of that person's uid gave it, for that pull request at that exact head, and no agent of the team can make it or change it. That it serves once, and within `merge.approval_max` (30 min by default), is checked by agentbus when it merges: by the team, so against a mistake.

**What it does not:**

- *That the person knew what they approved.* The title and the summary come from the team. The head's sha is bound; its content is to be read on the forge.
- *That nothing else merges.* The yes guards agentbus's road. An agent with a token that may merge can take the forge's. To close it: a protected branch there, and a token that cannot pass the protection. On GitHub, a fine-grained token limited to the
  repository, without `Administration`, and a rule that asks for the approval of somebody other than the token's owner.
- *That the person's rules are followed.* 31 settings are the person's alone to change (`review.depth`, `merge.approval_max`, the limits…), but they are in the team's file, which an agent can edit by hand. None of them gives a yes. Moving them to the keeper is
  possible later; the forge's protection is the better lock.
- *A person's account already taken over*, or a program that they started under it (§3).
- *A forged past.* The audit's chain shows an accident or a clumsy change. It has no key: whoever can write the file can make it again. In secure only the keeper and root can; in simple, any agent.

**Later, one account for each project**: `agentbus-team-<p>`, with a door of its own, and `may(uid, action, project)` refusing one team the others' projects. What is needed now is done by naming the project in each request and each act. Nothing more is prepared.

## 14. Secrets

| Secret | Where | Who can read it |
|---|---|---|
| sign-ins of the clients (Claude, Codex…) | each client's own file in the team's home | **every agent of the team**, of any provider |
| API keys | `services/<p>.env`, 0600, then the agents' variables | the same |
| the forge's token, git's credentials | the team's home | the same |
| an SSH key for git | the team's `.ssh`, 0600 | the same |
| topic, token, webhook of notifications | the team's `notify.toml`, 0600 | the same |
| the broker's TLS key, the list of external agents, the SSH key of the links | `/var/lib/agentbus`, 0700 | the keeper. In simple: every agent |
| a person's own keys | their home | that person |

- **The consequence, said at install:** *what you give to one agent, you give to them all.* So no personal token with access to everything, and no personal SSH key.
- **Least privilege.** The keeper holds what no agent needs. The team gets one token for the forge, limited to its repositories, with an end date; API keys with a spending limit where the provider has one.
- **Rotation.** Replace at the provider, `server login` or change the file, restart the agents concerned: a variable stays in a process until it ends. `server check` shows each secret's name, owner, mode and age, warns when a file is open to others, and never
  shows a value. `login-expiry` exists.
- **Revocation**, after a doubt: stop the team, revoke **all** of the team's secrets at their providers, not only the one seen leaking, then sign in again. The list above is the list to follow. A link's key or the broker's is made again by
  `external remove` and `add`.
- **Not in what is shared.** Ordinary backups leave secrets out; `--secrets` puts them in only encrypted with `age`. Health and history redact the shapes they know (`health.Redact`), which is a net, not a proof. The door's `facts` answers that a secret *exists*.
  The acceptance test plants a marked value in each row above, then looks for it in the logs, `server check`, a backup, the door's answers and the audit.

## 15. When something fails

Read in the broker's code and design at `43ded4dd`; "tried" is this page's §10.

| What happens | What is there already | What changes |
|---|---|---|
| **the team starts, no broker yet** | each service tries 5 times, about a minute in all, then **gives up for good** (tried) | **S1a**: waiting for the broker costs no try, as waiting for the repository already. It waits with a pause that grows to 30 s at most, writes *waiting for the broker*, says so in Health, and starts when the broker answers |
| the broker restarts | it finishes what it holds and says `closing`. A client looks for it for 5 s; reads are sent again. The dispatcher tries again after 1 to 30 s. The team does not stop (tried) | nothing |
| the answer to a write is lost | never sent again blindly: `ErrUnknown`, and the caller looks before it retries | nothing |
| a message taken and not acknowledged | delivered again, `attempt` 2. At least once; the reader recognises the id | nothing |
| the disk is full | the change is refused whole, reads go on, `disk` goes red. What was acknowledged is kept | `server check` says when the team's home and the keeper's data share a filesystem: an agent can then fill it for both. Separating them is advised, not required |
| one project's file is unreadable | that project alone fails; `quick_check` each hour; restore keeps the file it replaces | the keeper makes its own daily copy (§4) |
| **the server restarts** | services come back. Agents come back after a crash (`services.unplanned_restart`, 3 times in 24 h at most); after a planned restart they wait for a person | `services.planned_restart`, off in classic, set by `server install`. A project asleep or stopped stays so. Same limit of 3 in 24 h |
| work cut in the middle | the agent is relaunched on its session, its request is still *accepted* on the board and its messages are delivered again; the conductor takes an integration up from its record and does a cut check again; the leases expire | nothing. No second reconciliation |
| the link to a remote agent is cut | by PR 1487's design: messages wait, the link is made again after 1, 2, 5, 10 min | nothing. To be proven by its step E3 |
| `server team` dies | its unit restarts it; projects' services are units of their own and go on | the door is closed meanwhile, and busmon says so. Terminals return with it |

## 16. Changing mode

`server install --secure` or `--simple` on an installation, each step written in a journal of root's before it is done:

1. **Say** what will change, and how long the team will be stopped. To `--simple`, a red line: *any agent will again be able to forge a yes, and will read the keeper's keys*. The person types `simple`. A script needs `--accept-weaker`.
2. **Suspend** the projects, as `suspend` does, then the services; end every process of the team, and check that none remains.
3. **Copy** the data to root's own folder, byte for byte, then `quick_check` and a count of each project's records. Damage stops everything here, before any change. Root copies the files and never opens one as a database: a process of the team does, on the copy. What follows
   reads this copy alone, so a job of the team's that starts meanwhile changes nothing.
4. **Add the keeper**, to go to secure: the account `agentbus`, without a shell, its home a folder just made by root. An account of that name that this install did not make stops everything before step 2: nobody knows what it ran.
   - **Its files are named, one by one**: each `broker/<project>.db`, and `externals.json`. Never the folder: what else is there was put there by an agent, or may have been. Each is opened without following a link, and must be a plain file.
   - **A project's file is not copied but written again**: a process of the team reads its records, and the keeper writes them in a file of its own making. In simple an agent could keep a hard link or an open file, and it could also leave a **trigger** in the file: today's checks take such a file, and the trigger then writes a yes of its own
     at somebody's next write **[probe]**.
   - The old folder goes to the team's home, as it was. So do the archives made in simple: a restore of one is root's, like any file from elsewhere.

   **To go to simple**, the data goes to the team in the same way. The account `agentbus` stays, without a file or a process, and nothing runs as it. It is still one that no agent ran under, so the way back to secure takes it again, after checking that nothing waits under its name: no process, no job, no user unit, no linger, an empty home.
5. **New keys** for what agents could read until then: the broker's TLS key and the links' SSH keys. The list of external agents is shown, since an agent could have added one, and each is kept or removed by the person. The links' `ssh` reads no configuration but the one agentbus gives it (`-F`).
6. **Check** every owner and mode of §4, `quick_check` again, and the counts.
7. **Start** the keeper, try a request as a person, as the team and as a stranger; then the team.

**Any failure from 4 to 7 goes back**: files, owners and units as before, then start, then say which step failed. A power cut in the middle leaves the journal: nothing starts half changed, and `server rollback` or the same `install` finishes it. The copy is kept until the person removes it.

**Approvals.** Those waiting are dropped, and asked again. Those already given keep their value of then: the keeper writes a line in the audit, `mode: simple → secure`, with the date and who, and `audit` shows each yes with its mode. **A yes given in simple is
not made sure by the change**, nor is the past that came with it: `quick_check` finds damage, not a well-made lie. Whoever needs a past beyond doubt starts the project anew in secure and keeps the old file aside.

## 17. In busmon

No tab, no page. Health gains **one row**, in service modes only; with classic, it shows nothing more than today.

```
 Installation   secure · you: bernard, a person · remote 1 of 2
   enter: who may do what · the mode's limit · people · external agents, last seen
```

It is red or orange when it has something to say: the door closed, a wrong owner or mode, a secret open to others, a simple installation with more than one person, a remote link down. The broker, services, database, disk and last backup keep the rows they have.
On the top line, nothing. The rows come from the door's `facts`, in one answer, so Health costs no more requests than now.
