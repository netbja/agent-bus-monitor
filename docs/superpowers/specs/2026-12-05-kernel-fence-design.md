# A kernel fence around agent panes (kernel-fence)

- Status: r4, spec only, for review (subject `kernel-fence-spec`: foureyes, reviewer-codex,
  security). Not built. Questions Q1 to Q6 (§12) are for the person.
  - **r2 answers foureyes' reject at `5d0f240b`** (verdict `1796504423971-0`):
    1. The socket-connect right is no longer on `/tmp`, which holds the person's tmux server, X11,
       the session manager and the KeePassXC socket (P11). It is granted only on a 0700 folder the
       holder makes for each pane, and on the holder's own folder (§5.1, §5.2). `/tmp` keeps its
       file rights, and §3.2 says what that still allows. §10 has the new case.
    2. Codex's own sandbox cannot run inside any Landlock domain (P9, P10: bwrap's mount change is
       refused). §6.1 states it. Codex runs with its sandbox off under the fence. A read-only Codex
       role (`codex-review`) gets a project grant without file writes. Q6 asks the person.
    3. `~/.cache/agentbus` is no longer granted. Fenced panes get their own `XDG_CACHE_HOME`.
       §8 lists the read-back records: the two that agents write, which unfenced code reads, and
       the ones that stay outside every grant (§6.4, §6.6, §8).
    4. The re-challenge names this head, and its text matches the file. `5d0f240b` carried r1's
       text under another session's message (two architect sessions wrote one file; master's
       directive `1796504470586-0` leaves r2 to this one). `760f0a4b` (citation fixes) is folded
       in here.
  - **r3 answers foureyes' reject at `85f4051f`** (verdict `dnd3scqrmm4m`): the read-only Codex
    role no longer gets file rights on `.git`, only on `.git/worktrees/` (P12, a new probe). It
    has no fetch. §5.4 says what `.git/worktrees/` still allows, and `extensions.worktreeConfig`
    drops the grant. Q6's wording is now true. The note on "newest reading first" is in §8.
  - **r4 answers reviewer-codex's reject at `85f4051f`** (verdict `dnd3scri6m69`): with r2's file
    rights on `/tmp`, an agent could delete a live socket such as `/tmp/tmux-<uid>/default` and
    put its own listener there; the person's next tmux client would connect to the agent. The
    `/tmp` grant now also leaves out making sockets, making symlinks and moving things in from
    another folder (Landlock's `REFER`). P13 shows each route refused, including a symlink to the
    agent's socket and a folder moved in with a socket inside. What stays is deleting or moving the
    person's socket: a denial of service, not a hijack (§3.2). §10 has the replacement test.
- Asked by: the person's directive `1796503659315-0` (agrees to the Timon idea 2), routed by
  master's directive to architect. The background is the Timon evaluation,
  [`docs/evaluations/timon-2026-12.md`](../../evaluations/timon-2026-12.md) §1.5, and security's
  five notes in its verdict on `timon-analysis` (report `1796502954143-0`).
- Base: `origin/dev` at `9bf70c81`. Every line cited below is at that commit unless it says
  otherwise.
- Licence: written from the kernel's own interfaces and our probes (§2.2, Appendix A). No Timon code
  or text is used; its behaviour is cited only where the evaluation already cites it.
- Later item noted, not designed here: idea 3, a client config folder per profile, applies only if
  a profile ever runs another provider through Claude Code's program (§6.1 makes room for it).

## 0. In plain words

On Linux, the holder would start each agent inside a kernel fence before the agent's program runs:

- **Writes:** the agent can write only its project, `/tmp` and a few named folders.
- **Sockets it may use:** only those in a folder the holder made for that pane, and the holder's
  own.
- **Sockets:** it cannot connect to Docker, D-Bus, the person's `systemd --user` or the person's
  ssh-agent. It can still reach the bus and the holder.
- **Other processes:** it cannot trace or signal any process outside its own fence: not the
  person's shells, not another agent.

The fence is a kernel feature. It needs no daemon and costs nothing at run time. It works in a pure
terminal and on a small PC.

What it costs the team:

- Claude Code and Codex need a config folder of their own for fenced agents, and the person signs
  in once in that folder (Q1).
- Agents must keep their worktrees inside the project.
- Docker is out of reach for agents.
- Codex's own sandbox cannot run inside the fence, so Codex agents rely on the fence instead
  (Q6).

macOS has no equivalent we can use, so agents there start unfenced, with a notice.

## 1. What the person asked, and the scope

The person agreed to the Timon idea 2: "a kernel fence for agent panes (Landlock for paths, seccomp
against typing into another terminal)". The directive asks for:

- what the fence protects against;
- what it breaks;
- how it launches per client and platform, Linux first;
- the fallback when the kernel lacks it;
- the footprint on a small PC;
- the test plan on the disposable broker;
- the build as small PRs;
- questions for the person.

In scope: the panes the holder starts (boot roles, pops, self-repair relaunches), on Linux.

Out of scope (§13): services (dispatcher, conductor), the person's own terminals, busmon, macOS
enforcement, and network filtering by host.

## 2. What exists

### 2.1 Our code (premises, each cited)

- **How a pane starts.**
  - The holder serves `start` with `TemplateLaunch.Command` (`holder/launch.go:37-87`). A fresh
    start's command is `env ROLES_TOML=<manifest> <launcher> <role> <project> [--profile p]`
    (`holder/launch.go:84-88`); a resume's is `rolecfg.ResumeArgv`'s (`holder/launch.go:78-82`).
  - `start` runs that argv in a new pty (`holder/server.go:463-560`). The pane is born in its own
    cgroup when the holder is delegated (`holder/server.go:497-531`); otherwise it goes through the
    scope wrapper's argv (`holder/server.go:537-539`).
- **Where the launcher comes from.**
  - The launcher is `<AGENTBUS_HOLDER_REPO>/scripts/agent-launch` (`cmd/agentbus/holdercmd.go:188,194`).
    `agentbus up` records that variable (`service/env.go:28-39`).
  - Here it is the project checkout itself: all three service env files hold
    `AGENTBUS_HOLDER_REPO="/data/projects/agent-bus-monitor"` (probe: `grep` over
    `~/.config/agentbus/services/*.env`).
  - `agent-launch` execs `$AGENTBUS_BIN roles launch` (`scripts/agent-launch:15`). `AGENTBUS_BIN`
    defaults to the checkout's own build (`scripts/lib/roles.sh:7`). This pane's environment holds
    `AGENTBUS_BIN=/data/projects/agent-bus-monitor/agentbus`.
  - **So the launcher and the binary it runs are both files that agents can write.** A fence
    applied by either one could be removed by an agent before the next launch. This decides the
    seam (§4).
- **What the launcher does before exec.** In order, `rolecfg.LaunchProfileResume`
  (`rolecfg/launch.go:537-720`):
  - reads the launch cache (`launchCache`, `rolecfg/launch.go:262`);
  - writes Codex's rules file for the rules roles (`codexRulesAtLaunch`, `rolecfg/codexrules.go:217`);
  - writes Grok's hook file (`grokTurnHooks`, `rolecfg/grokhooks.go:81`);
  - runs `agentbus bind`, then execs the client (`rolecfg/launch.go:690-719`).
- **The holder's in-tree rule.** A peer that descends from the holder may read, but never
  `start`, `close`, `submit` or attach to type (`holder/server.go:297,360-434`).
  - The rule rests on the process tree (`InTree`, `holder/peer.go:54`). A process started through
    `systemd-run --user` is not in that tree.
  - **Today an agent can reach that path:** with `/run/user/1000/systemd/private` or the D-Bus
    socket, it gets an out-of-tree process that the holder treats as the person. The fence closes
    this (P3).
- **`agentbus run --cap` inside a pane.** `Classify` returns `InHolder` for a holder unit or an
  agent's scope (`internal/caprun/caprun.go:46-60`). `systemd-run` is used only for `UserManager`
  (`internal/caprun/caprun.go:121-127`). A fenced pane therefore never needs the systemd socket for
  its caps.
- **Settings the agents cannot set by environment.** `MachineOnly` and `PersonOnly` keys are read
  from `config.toml` alone (`config/keys.go:68-82`); see `limits.command_memory` and the other
  `limits.command_*` keys (`config/keys.go:1036-1040`). busmon shows a `PersonOnly` key and never
  writes it (`cmd/busmon/settings_page.go:35-37`).
- **The tool-rule denies** go to Claude as `--settings` JSON at each launch (`settingsJSON`,
  `rolecfg/launch.go:736-783`). They do not live in the person's `~/.claude/settings.json`.

### 2.2 The host (probes on a throwaway process, this machine, 2026-12-05)

Kernel `7.3.6-300.fc45.x86_64`. The LSM list includes `landlock`
(`/sys/kernel/security/lsm`).

The probe, Appendix A, runs in the scratchpad. It applies a ruleset, then tries each action in the
same process and in an exec'd child.

| # | Probe | Result |
|---|---|---|
| P1 | `landlock_create_ruleset(NULL, 0, VERSION)` | ABI **11** |
| P2 | write in a granted folder / in a folder not granted, then the same from an exec'd `sh` | allowed / **refused** (EACCES), both in the process and in the child |
| P3 | `connect()` to `/run/user/1000/bus`, `/run/user/1000/systemd/private`, `$SSH_AUTH_SOCK`, `/var/run/docker.sock`, with the handled filesystem rights including bit `0x10000` | all **refused** (EACCES); a socket in a granted folder: allowed |
| P3b | the same without bit `0x10000` | all four **allowed**. So pathname sockets are fenced only by that right, which `golang.org/x/sys` v0.47 has no name for. |
| P4 | abstract socket `@llprobe-abs` with `LANDLOCK_SCOPE_ABSTRACT_UNIX_SOCKET` | **refused** (EPERM) |
| P5 | TCP `connect` to `127.0.0.1:6380` with `NET_CONNECT_TCP` handled and no port rule | **refused**: a TCP fence must name the broker's port |
| P6 | `ptrace(ATTACH)` and `kill(SIGCONT)` on a `sleep` started outside, with `LANDLOCK_SCOPE_SIGNAL` | before the fence: allowed; after: **refused** (EPERM) for both |
| P7 | the fence on one locked OS thread, no `TSYNC` flag, then `syscall.Exec` (5 runs) | the child is fenced in all 5 runs |
| P8 | `ioctl(TIOCSTI)` on `/dev/tty` in a pty, before and after the fence | refused both times (EIO): `/proc/sys/dev/tty/legacy_tiocsti` is `0` here |
| P9 | `bwrap --ro-bind / / --dev /dev true` inside the fence (`/` read, `/dev`, `/tmp` and a folder granted, `/proc` writable) | **fails**: first "setting up uid map: Permission denied" (with `/proc` read-only), then "Failed to make / slave: Operation not permitted" (with `/proc` writable). Landlock refuses mount changes inside a domain. Unfenced: exit 0 |
| P10 | `codex sandbox -- sh -c …` (codex-cli 0.169.0) inside the fence | **fails**: with `/tmp` not granted, a panic on its lock in `/tmp/codex-bwrap-synthetic-mount-targets-1000`; with `/tmp` granted, the same bwrap error as P9. Unfenced: the command runs, and a write is refused as read-only |
| P12 | in a scratch repository, under a fence granting `/` read, the pane's folder, and only `.git/worktrees/` (existing): `git worktree add --detach <pane>/rv <sha>`, `git status` in the main checkout, then writes to `.git/hooks/pre-commit`, `git config core.hooksPath`, and a project file | the worktree add, `git status` and `git log` in the new worktree all work; the hook, config and project writes are **refused**. `find .git -newer <stamp>` lists only `.git/worktrees/rv/` and its `commondir`, `gitdir`, `HEAD`, `index`, `logs/HEAD`, `ORIG_HEAD`, `refs` (git 2.56.1). This matches foureyes' probe in verdict `dnd3scqrmm4m` |
| P13 | a stand-in for `/tmp` (a `mktemp -d` folder) holding a live listening socket made outside the fence, granted as §5.1's `/tmp` row; the pane's folder granted everything | **refused:** bind a new socket there; bind at the live path after removing it; rename, hard-link or symlink a pane socket there; move in a pane folder holding a socket (EXDEV), and a pane file (EXDEV). **Allowed:** remove the live socket, rename a folder within the stand-in, FIFOs, regular files, renames in one folder. With `REFER` kept, moving in a pane folder that holds a socket was **allowed**: that is why `REFER` is left out |
| P11 | `ss -xlp`: pathname sockets listening under `/tmp` | the tmux server (`/tmp/tmux-1000/default`), Xwayland (`/tmp/.X11-unix/X0`, `X1`), KDE's session manager (`/tmp/.ICE-unix/16468`), Brave's `SingletonSocket`, the codebase-memory daemon (`/tmp/cbm-daemon-1000/…`), and agents' review brokers (`/tmp/review-*/r.sock`, `/tmp/coder2-redis/s.sock`) |

Other facts about this host:

- `/proc/sys/kernel/yama/ptrace_scope` is `0`. **Without a fence, any agent can trace the person's
  own shells today.** P6 shows that the fence ends this.
- Claude Code writes `~/.claude.json` by writing a temp file next to it and renaming it over the
  original: there are 80+ leftover `~/.claude.json.tmp.<pid>.<hex>` files in `$HOME` (`ls -la ~`).
  - So a Claude using the person's folder needs create and rename rights on **`$HOME` itself**.
  - Landlock grants a right on a folder for everything under it. That grant would let an agent
    replace `~/.bashrc`.
  - **A fenced Claude cannot share the person's config.** See §6.1.
- Go's caches:
  - The person's Go env pins `GOCACHE=/data/cache/go-build` (`go env GOENV` is
    `~/.config/go/env`, which holds one line, `GOCACHE`). That folder is 287G (`du -sh`).
  - `GOMODCACHE` is `~/go/pkg/mod`, 1.7G. The old `~/.cache/go-build` is 879M.
  - So `XDG_CACHE_HOME` alone does not move Go's build cache here. The holder must set `GOCACHE`
    itself (§6.4).
- 47 of this project's worktrees are outside the checkout (`git worktree list`). The docs and
  onboard skills create sibling worktrees: `skills/agent-bus-docs/SKILL.md:17`,
  `skills/agent-bus-onboard/SKILL.md:61`.

**Not checked:**

- **Which ABI added each newer right.** The rights are bit `0x10000` (pathname socket connect),
  `RESTRICT_SELF_TSYNC` and the scopes. PR 1 reads it from the kernel's documentation and records it
  in the code's table. Until then, the code asks the running kernel (§7.1) and does not rely on
  version numbers.
- **Raspberry Pi OS kernels.** Whether they enable Landlock is unchecked.

## 3. What the fence protects against, and what it does not

### 3.1 Closed by the fence

| # | Threat today (same uid, no fence) | How the fence closes it | Evidence |
|---|---|---|---|
| T1 | An agent writes outside its work: `~/.bashrc`, `~/.ssh/authorized_keys`, another project, the person's `~/.claude/settings.json` or hooks | Writes are granted only on the listed folders | P2 |
| T2 | An agent starts an out-of-tree process (`systemd-run --user`, D-Bus activation). The holder then takes it for the person and it may `start`, `submit` or attach to type: a second pane writer | `connect()` to the systemd and D-Bus sockets is refused | P3 |
| T3 | An agent uses Docker (root-equivalent) or the person's ssh-agent (push anywhere with the person's keys) | The same pathname-socket refusal | P3 |
| T4 | An agent traces or signals the person's shells, busmon, the holder or another agent: keystroke injection, memory reads | `LANDLOCK_SCOPE_SIGNAL`, and Landlock's ptrace restriction | P6 |
| T5 | An agent reaches a local service over an abstract socket (some D-Bus and X11 setups) | `LANDLOCK_SCOPE_ABSTRACT_UNIX_SOCKET` | P4 |
| T6 | An agent connects to local TCP services other than the broker (a Docker TCP API, databases) | `NET_CONNECT_TCP` with a port list (§5.3) | P5 |
| T7 | `TIOCSTI` or `TIOCLINUX` into its own terminal, typed as if by the person | Already refused on kernels with `legacy_tiocsti=0` (P8). Elsewhere, a seccomp filter (PR 6) | P8 |
| T8 | A setuid program gives an agent more rights | `no_new_privs`, which Landlock requires anyway | kernel interface |

### 3.2 What the fence does not close (stated, so nobody relies on it)

- **The holder socket and the broker stay reachable.** Agents need both: `bind`, `screen` and
  `subscribe` go through them. "One pane writer" still rests on the holder's in-tree rule
  (`holder/server.go:360-434`). "Each agent writes only its own" still rests on the broker ACL. The
  fence makes the in-tree rule hold, because T2 is closed, but it does not replace it.
- **Reads in v1.** A fenced agent still reads everything the uid reads: `~/.ssh` private keys,
  `~/.config/gh`, `redis.env`, browser profiles. With port 443 open (the client's own API needs
  it), the agent can still send them out.
  - A read wall is possible, because Landlock grants reads by folder too. It is a separate step
    (Q5, PR 8).
  - A token held in a long-lived process stays readable through `/proc/<pid>/environ` by a
    same-uid process in the same fence (security's §1.6 note).
- **The project's own executable files.** The fence must let an agent write its project. So the
  agent can still plant code that the person's unfenced tools run later:
  - `.git/hooks/*` and `.git/config` (`core.hooksPath`, `core.fsmonitor`);
  - the repository's `.claude/settings.local.json`;
  - the launcher `scripts/agent-launch` and the `agentbus` build (§2.1).

  Landlock cannot remove a subfolder from a granted folder. PR 7 detects these changes instead:
  - A digest of `.git/hooks`, `.git/config`, `.claude/`, the launcher and the installed
    `roles.toml` (`ROLES_TOML`: it says which roles the dispatcher may start, auto-pop §5.1) is
    taken by the holder, outside the fence, at each start.
  - Sentinel compares it at each review and names a change to master and the person.
  - That is detection, not prevention, and the spec says so.
- **`/tmp` stays writable, and it is shared.** The fence keeps file rights on `/tmp` (Claude's
  `/tmp/claude-<uid>`, tools that ignore `TMPDIR`), without sockets, symlinks or moves from
  another folder (§5.1, P13). So a fenced agent can still:
  - change files that other agents or the person keep there: review copies (`/tmp/fy-*`), scratch
    folders, a stopped review broker's folder;
  - **remove or rename the person's live sockets** (`/tmp/tmux-<uid>/default`, `/tmp/.X11-unix/X0`,
    the session manager's): the person's next tmux client or X11 program finds no server. That is a
    denial of service. It is not a hijack: the agent cannot put a socket, a symlink, or a folder
    holding either at that path (P13), so no unfenced client can reach the agent through it.
  - A per-agent `/tmp` needs a mount namespace, which Landlock alone cannot give (P9). It stays
    out of scope (§13). It would also close the denial of service.
  - A tool that moves a file into `/tmp` from another folder gets EXDEV (P13). `mv` then falls back
    to a copy [`mv` documents this; not probed]. Go's `os.Rename` returns the error, so a test
    that does that fails, and the week at `enforce` (§10) names it.
- **The read-only Codex role and `.git/worktrees/`.** It can disrupt another worktree's metadata,
  but it cannot write hooks, config or project files (P12, §5.4).
- **Agent-written records that unfenced code reads back.** Two of them exist today, and the fence
  neither widens nor closes them (§8): the context fill per session, and Claude's rate-limit
  windows. Both are written by `agentbus statusline` inside a pane (`cmd/agentbus/quotacmd.go:155-156`),
  and the dispatcher reads them (`internal/dispatchsvc/dispatchconfig.go:268`, `quota/config.go:149`).
- **HTTPS anywhere.** Landlock filters TCP by port only, not by host. Port 443 must stay open for
  the client's API, the Go proxy and `gh`.
- **macOS.** No fence (§7.3).
- **Anything already open before the fence.** File descriptors inherited from the holder, such as
  the pty, are not checked again. The holder passes only the pty and the standard ones.

## 4. The seam: the holder fences the child, before the launcher runs

**Rule.** The decision to fence, and the plan, come only from things no agent can write: the
installed holder binary, `config.toml` and the holder's own facts. The fence is in place before any
file an agent can write is executed.

Why neither the launcher nor `agentbus roles launch` can apply it: both are agent-writable in this
project (§2.1). An agent would rebuild `agentbus` without the fence, and the next pop would start
unfenced.

**How.**

1. `TemplateLaunch.Command` prefixes both argv paths, fresh and resume (§2.1), with the holder's
   own helper:
   `<holder exe> __fence <plan> -- env ROLES_TOML=… <launcher> <role> <project> …`.
   - `<holder exe>` is the running holder's own binary (`/proc/self/exe` at holder start). Its path
     is the installed one under `~/.local/share/agentbus/holder/<version>/` (the unit's
     `ExecStart`), which no fence grants.
   - `<plan>` is the plan from §5, passed as one argument (JSON, base64). The holder computes it;
     the helper never reads `roles.toml`.
2. The scope wrapper stays outside the helper: scope, then fence, then the launcher. This is the
   order the evaluation describes in Timon (resource scope first, fence last); our code is our
   own.
3. The helper does everything on one OS thread (`runtime.LockOSThread`), then calls
   `syscall.Exec`:
   - `prctl(PR_SET_NO_NEW_PRIVS)`;
   - `landlock_create_ruleset` with the rights this kernel knows;
   - one `add_rule` per grant;
   - `landlock_restrict_self`;
   - from PR 6, the seccomp filter.

   P7 shows that a locked thread with no `TSYNC` is enough. `TSYNC` is used when the kernel
   offers it.
4. **Everything after that is inside the fence:** `agent-launch`, `agentbus roles launch`
   (including the bind; the Codex rules and Grok hook writes move to the holder, below), the client, its tools, MCP servers, `go test`,
   and `agentbus run --cap`. Landlock domains are inherited across fork and exec, and they stack
   (P2).
5. **Self-repair** relaunches through the holder's `start` (decision 2026-11-09), so it is fenced
   too.
6. **A person who runs `agent-launch` in their own terminal gets no fence.** That is the person's
   own act, and the start notice says it (§7.2).

Launcher writes that need a grant or a move (detail in §6.6):

- the launch cache: `AGENT_LAUNCH_CACHE` is set by the holder to the pane's own folder (§5.1), so
  no other pane can plant a prompt in it (`rolecfg/launch.go:270-271` names that risk);
- Codex's rules file: moved to the holder, before the fence;
- Grok's hook file: moved to the holder, before the fence.

## 5. The plan: what a fenced pane may do

The plan is computed by the holder at each `start`, from the facts below. It is never a list
written by hand per role. A role differs only where §5.4 says so.

### 5.1 Filesystem

| Grant | Rights | Why | Source of the path |
|---|---|---|---|
| `/` | read, read dir, execute | v1 reads everything (§3.2); a read wall is Q5 | fixed |
| the project checkout (`AGENTBUS_HOLDER_DIR`, `service/env.go:38`), `.worktrees/` included | all filesystem rights | the agent's work, git included | the holder's env file |
| the pane's folder: `/tmp/agentbus-pane-<project>-<role>-<random>` | all filesystem rights, **and** connect to sockets (bit `0x10000`) | `TMPDIR` (Go's `TempDir`, test sockets in `t.TempDir()`), the launch cache, and the disposable test broker (§6.3) | made by the holder before the fence, `mkdtemp`, 0700, owner and mode checked after; removed at the pane's end |
| `/tmp` | read, write, truncate, make regular files, folders and FIFOs, remove, rename within one folder. **Not:** the connect right, making sockets (`MAKE_SOCK`), making symlinks (`MAKE_SYM`), or moving or linking from another folder (`REFER`), so nothing can put a socket or a symlink in `/tmp` (P13) | Claude's `/tmp/claude-<uid>` and tools that ignore `TMPDIR` | fixed |
| `/dev/null`, `/dev/zero`, `/dev/urandom`, `/dev/tty`, `/dev/ptmx`, `/dev/pts` | read, write, ioctl on devices | terminals and the usual devices | fixed |
| the fenced client folder (§6.1) | all, except what §6.1 removes | the client's sessions and state | per client |
| the fenced cache root, set as `XDG_CACHE_HOME` (§6.4) | all | agentbus's own caches as written from inside a pane, the client's caches, Go's build cache, and `GOMODCACHE` beside them | Q2 |
| `$XDG_RUNTIME_DIR/agentbus/<project>/` | connect to sockets (bit `0x10000`) and read | the holder socket (`AGENTBUS_HOST`). Its only entries are this project's holder sockets and keys (`ls -la`) | the holder's own socket path |
| `config.toml`'s `fence.extra_write` | all except the connect right | a folder the person grants (§8) | `config.toml` only |
| `config.toml`'s `fence.extra_connect` | connect to sockets only | a socket folder the person grants, such as an MCP daemon's (P11's codebase-memory) | `config.toml` only |

Nothing else under `$HOME` is writable. In particular these are **never** in a write grant, and a
test pins each one (§10):

- `~/.claude`, `~/.claude.json`, `~/.codex`;
- `~/.config` (agentbus's own folder included);
- `~/.cache/agentbus`, the person's own: unfenced code reads its records back (§8);
- `~/.ssh`, `~/.gnupg`;
- `~/.local` (the installed release and the holder binary);
- `~/.bashrc` and the other shell files.

### 5.2 Sockets and scopes

- **Pathname sockets:** only those under a grant that carries the connect right (bit `0x10000`):
  the pane's own folder, the holder's folder, and the person's `fence.extra_connect`. Nothing
  under `/tmp` outside the pane's folder: not tmux, X11, the session manager or a browser (P11),
  and not another pane's test broker. The broker itself is on TCP here (§5.3).
- **Abstract sockets and signals:** scoped (`LANDLOCK_SCOPE_ABSTRACT_UNIX_SOCKET`,
  `LANDLOCK_SCOPE_SIGNAL`).
  - An agent may still signal and trace what it started: `go test`'s children and the test broker
    it launched.
  - It may not signal or trace another agent's processes or the holder.

### 5.3 TCP (when the kernel handles `NET_CONNECT_TCP`)

- **Connect allowed to:**
  - 443 (the client's API, the Go proxy, `gh`);
  - the broker's port, read from the URL the holder gives the agents (6380 here);
  - 80 (for a redirect some installers take; to drop if PR 2's run never uses it).
- **Bind allowed:** none in v1.
  - The disposable test broker uses a unix socket in the pane's folder (§6.3).
  - A test that binds TCP fails, and that failure becomes a named grant.
- **A remote broker over an SSH tunnel** is a local port, named the same way.

### 5.4 Per role

| Role | Difference | Why |
|---|---|---|
| master, docs | + `$SSH_AUTH_SOCK` (connect) and TCP 22, **only if Q4 is A** | they deliver and push (decision 2026-11-02, forge delivery) |
| every other role of the current `roles.toml` (`grep '^\[roles\.' roles.toml` at `9bf70c81`: `coder`, `coder2`, `foureyes`, `reviewer-codex`, `security`, `architect`, `sentinel`, `concierge`, `deploy`, `infra`, `ui-grok`, `ui-kimi`), and any added later | none | no push, no Docker, no ssh. `deploy` and `infra` may need Docker or ssh for their work: a question for the person when either is first fenced, not a grant here |
| a role whose Codex profile has `sandbox = "read-only"` (today `reviewer-codex`, profile `codex-review`, `roles.toml:126-131`) | the project checkout without file writes (read, read dir, execute only), `.git` included. One folder only gets file rights: `.git/worktrees/`, which the holder makes before the fence if it is missing. Review worktrees go in the pane's folder (`git worktree add --detach $TMPDIR/review-<task> <sha>`). No fetch: the reviewer reads commits already in the shared object store, and asks master for any other | Codex's own read-only sandbox cannot start inside the fence (P9, P10), so the fence carries the read-only rule instead (§6.1, Q6). P12 shows that `git worktree add --detach` writes nothing in `.git` outside `.git/worktrees/<name>/` |

The roles.toml value used here can only **narrow** a grant below §5.1, never widen it. An agent
that edits it can at most give a read-only role the write grant every other role already has
(§8).

What the read-only role can still do with `.git/worktrees/` (§3.2):

- change or remove another worktree's metadata (its `HEAD`, `index`, `gitdir`): this disrupts a
  coder's worktree, but it is not code the person runs;
- plant `config.worktree` files, which git reads only when `extensions.worktreeConfig` is on. It is
  off here (`git config --get extensions.worktreeConfig` exits 1). The holder checks it at each
  start, and if it is on, it drops the `.git/worktrees/` grant: the role then reviews by reading
  only.

`concierge` reads every project of the host (`skills/concierge/SKILL.md`). In v1 it reads through the
`/` grant and writes only its own project, like every role.

## 6. What it breaks, and what changes with it

### 6.1 The client's config folder (the main cost)

- **Claude Code.**
  - It cannot use the person's `~/.claude` and `~/.claude.json` under the fence. The rename shown
    in §2.2 needs rights on `$HOME`.
  - So a fenced Claude runs with `CLAUDE_CONFIG_DIR` set to a folder kept for fenced agents. Q1
    decides: one per machine, recommended, or one per project. The folder lives under
    `~/.local/state/agentbus/fence/claude/`.
  - We already record `CLAUDE_CONFIG_DIR` per agent (`bus/stream.go:117-121`, `cmd/agentbus/bind.go:79`).
    That config folder's own `.claude.json` holds that client's trust and settings state [inferred:
    PR 3 probes where Claude writes `.claude.json` when `CLAUDE_CONFIG_DIR` is set].
- **What the person must do once:** sign in to Claude in that folder. The command would be
  `agentbus fence login claude`, which runs `claude /login` with that `CLAUDE_CONFIG_DIR` in the
  person's own terminal, unfenced.
  - We never copy or move the person's credentials (Timon evaluation §1.6, refused).
  - The cost is one more sign-in, and it uses the subscription's normal limits.
- **What the agents no longer inherit from the person's `~/.claude`:**
  - the person's hooks (today `~/.claude/hooks/cbm-*`);
  - the person's statusLine, which carries the context fill (decision 2026-10-27, context fill);
  - plugins, user skills and MCP servers.
  - agentbus writes what the agents need into the fenced folder's `settings.json`, the whole file
    at each launch, before the fence (in the holder). That is the statusLine command, the turn
    hooks and the skills links.
  - The person's other entries stay theirs. A role that needs an MCP server gets it from
    `roles.toml`'s profile, as `codeIntelRelay` does today (`rolecfg/launch.go:612-621`).
- **The fenced folder is writable by fenced agents**, because the root rename needs it. Two
  consequences, each with its answer:
  - An agent can plant hooks or allow rules there for the next fenced agent of the same folder.
    - The holder rewrites `settings.json` whole at each start, from the role's settings.
    - If the file's digest differs from what it last wrote, the start log names it: "the fenced
      settings were changed since the last launch".
    - Those hooks would run inside the fence anyway.
  - **Nothing written there reaches the person's own unfenced sessions.** That is the point of
    security's note on §1.5.
- **Trust:** the onboarding spec's trust read (§7, its r4 §12.3) reads the fenced folder for a
  fenced agent. PR 3 changes that read. This also answers idea 3: a per-profile folder is the same
  mechanism with one more key.
- **Codex:**
  - It gets `CODEX_HOME` set to a fenced folder in the same place.
  - Its `rules/` and `config.toml` are written by the holder before the fence, each time.
  - They are not in a write grant: PR 3 grants Codex's working subfolders one by one, from a
    measured list.
  - **Codex's own sandbox cannot run inside the fence** (P9, P10). On Linux it uses bubblewrap,
    and Landlock refuses the mount change bubblewrap needs, whatever we grant. This is the same
    failure the Timon evaluation reports, where Timon runs Codex with no sandbox under its own
    fence (evaluation §1.3, `codex.js:601-607`).
  - So under the fence, the holder launches a Codex role with `sandbox = "danger-full-access"`,
    and the fence is the boundary:
    - a `workspace-write` role gets §5.1's grants, which are narrower than Codex's own
      `workspace-write` (no sockets, no signals outside);
    - a `read-only` role gets §5.4's read-only project grant.
  - The swap happens only when the fence is in force with its file and socket parts. When the
    fence is off, or `auto` lacks either part, Codex keeps its own sandbox as configured, and the
    notice says so (§7.1).
  - The approval mode (`approval`, `reviewer`, `reviewer_rules`) is unchanged.
  - Q6 asks the person whether to fence Codex roles this way, or to leave them unfenced with
    their own sandbox.
- **agy, kimi, grok:** each client's folder is measured in PR 3 the same way. Until a client is
  measured, it starts with `fence.mode = auto` treated as off for that client, and the notice
  says so.

### 6.2 Worktrees outside the project

47 worktrees are siblings of the checkout (§2.2). A fenced agent can neither create nor write
them. PR 4 changes the two skills that make sibling worktrees (docs, onboard) to
`.worktrees/<name>`. Existing siblings stay readable; finishing work in one needs the person's
`fence.extra_write` or a move.

### 6.3 Docker

`docker compose up` from an agent is refused (T3, by design). The test broker is already a
`redis-server` started by `agentbus` on a unix socket, today in a 0700 folder under the working
folder (`docs/testing-redis.md:21,39`). Under the fence it moves to `$TMPDIR`, the pane's folder,
which is the only place a fenced agent may connect to a socket it made. PR 4 changes `--test-broker`
and `docs/testing-redis.md`, and the `CLAUDE.md` example that names `/tmp/agentbus-test/redis.sock`.
A broker another pane started is refused (§5.2), so each agent runs its own. A role that truly needs Docker is a person's decision (§8,
`fence.extra_write` cannot grant a socket outside it; a role exception would be a new question).

### 6.4 Caches

- **The risk of shared caches.** A fenced agent that writes the person's `~/.cache/go-build` or
  `~/go/pkg/mod` can poison the person's own later builds. Go trusts its build cache and its module
  cache as written.
- **The fenced cache root.** The holder sets `XDG_CACHE_HOME` for every fenced pane to
  `~/.local/state/agentbus/fence/cache/`. That moves, with no other change:
  - agentbus's own cache (`quota.CacheDir` reads `XDG_CACHE_HOME`, `quota/claude.go:153-156`);
  - the clients' and MCP servers' caches that follow the same rule (`os.UserCacheDir` returns
    `$XDG_CACHE_HOME` on Unix: `go doc os.UserCacheDir`).

  Go's caches need explicit variables, because the person's Go env can pin them (§2.2: here
  `GOCACHE=/data/cache/go-build`). The holder sets `GOCACHE` and `GOMODCACHE` under the fenced
  root, and the environment wins over the Go env file. The person's `~/.cache/agentbus` and Go caches are
  then never written by a fenced pane. What unfenced code still reads from the fenced root is
  listed in §8.
- **Q2 decides whether Go and npm caches are shared.** Recommended: they stay in the fenced root,
  as above.
  - The cost is one cold build, then a second cache that grows with the agents' builds.
  - Today the person's shared build cache is 287G and the module cache 1.7G (§2.2), most of it
    probably the agents' own test and mutant builds [inferred]. So the person's cache would shrink
    by about as much as the agents' cache grows. The other answer points `GOCACHE` and `GOMODCACHE` at the person's own caches and
  grants them, with the poisoning risk above.

### 6.5 Signals and processes

- An agent can no longer kill a test broker started by another agent, or the person's processes
  (P6). It is the intended effect; a stale broker is cleaned by the person or by its starter.
- `agentbus run --cap` kills its own child, which is in the same fence, so it is not affected.

### 6.6 Launcher writes

| Write today | Under the fence |
|---|---|
| launch cache, `~/.cache/agentbus/launch` (`rolecfg/launch.go:262-266`) | the pane's folder, through `AGENT_LAUNCH_CACHE` (§4) |
| `agentbus statusline`: context fill and Claude's rate windows (`cmd/agentbus/quotacmd.go:155-156`) | in the fenced cache root. PR 3 makes the dispatcher read that root as well as the person's, newest reading first (§8) |
| other agentbus cache files a command in a pane may refresh (`models.json`, `latest.json`, `redis-latest.json`, `client-codex.json`, `quota-*.json`, `up-<p>.lock`) | their fenced copies; the person's stay as they are. PR 2's test lists each command a role runs, and checks that none fails on a refused write |
| Codex rules, `$CODEX_HOME/rules/agentbus-<p>.rules` (`rolecfg/codexrules.go:217`) | moved to the holder, before the fence; not writable inside |
| Grok hooks file (`rolecfg/grokhooks.go:81`) | moved to the holder, before the fence |
| `agentbus bind` (broker, holder socket) | allowed (§5.2, §5.3) |

## 7. Platforms and fallback

### 7.1 Linux: what the kernel offers decides what is fenced

At each start, the helper asks the kernel for its ABI (P1). Then it tests each newer right by
creating a throwaway ruleset with it: P3b's method, not a version table. The plan's parts map to
those facts:

| Part | Needs | Missing |
|---|---|---|
| writes (T1) | Landlock | no fence at all |
| pathname sockets (T2, T3) | the `0x10000` right | T2 and T3 stay open |
| TCP ports (T6) | `NET_CONNECT_TCP` | T6 stays open |
| scopes (T4 signals, T5) | `SCOPE_SIGNAL`, `SCOPE_ABSTRACT_UNIX_SOCKET` | T4 and T5 stay open; Landlock's ptrace rule still holds for T4 |
| `TIOCSTI` (T7) | `legacy_tiocsti=0`, or seccomp (PR 6) | T7 stays open |

**`fence.mode`** (a `Project`, `MachineOnly`, `PersonOnly` key; §8):

- `off`: no fence.
- `auto`: the fence with every part this kernel offers. The start log, and the pane's first line,
  name each missing part ("fence: pathname sockets not fenced on this kernel: Docker, D-Bus and
  ssh-agent stay reachable"). The start goes on.
- `enforce`: a start whose kernel lacks writes or pathname sockets is refused. The holder's reply
  names the missing part, and busmon shows it as a failed start. Missing TCP, scope or `TIOCSTI`
  parts are named, not refused (T2 and T3 are the escapes; the rest narrow).
- **Codex roles** turn off their own sandbox (§6.1) only when both the file part and the socket
  part are in force. Otherwise they keep it, and the notice says "codex: own sandbox kept, the
  fence is partial".

### 7.2 Notices

The pane's first line (from the helper, before exec) states the mode and the parts in force:

```
fence: enforce, ABI 11: writes, sockets, tcp 443/6380/80, scopes
```

A person who launches `agent-launch` by hand sees `fence: none (not started by the holder)` from
`roles launch`.

### 7.3 macOS

There is no fence. `sandbox-exec` is deprecated and Timon fences nothing there either (evaluation
§1.5). The holder on macOS writes `fence: none (macOS)` once per start. Out of scope until Apple
offers a supported interface; Codex's own Seatbelt sandbox still applies to Codex.

## 8. Settings and who may change them

New keys in `config/keys.go`, all `MachineOnly` and `PersonOnly`, with a per-project value
(`[project.<name>]`). The `PersonOnly` + `Project` pair already exists for the code-intel keys
(`config/codeintel_test.go:40`):

- `fence.mode`: `off`, `auto` or `enforce`. Default `off` until Q3 is answered.
- `fence.extra_write`: a list of absolute folders. Each must exist and be a folder, not a symlink.
  None of them may be, or contain, a path from §5.1's "never" list. A refused entry is named and
  skipped.
- `fence.extra_connect`: a list of absolute folders where sockets may be connected to. The same
  checks apply, and none may be `/tmp`, `$XDG_RUNTIME_DIR` or a parent of either. Those hold the
  person's sockets (P11, T2).
- Neither list may name `/tmp`, `$XDG_RUNTIME_DIR` or a parent of either for `extra_write` too:
  a full write grant there would give back the socket, symlink and move rights that §5.1 leaves out
  of `/tmp`, and with them the hijack of P13.

**The grant of authority.** Who can turn the fence off or widen it:

| Input | Names or proves | Who can write it | Holds with the fence on? | Under the broker ACL / a client sandbox |
|---|---|---|---|---|
| `config.toml` (`fence.*`) | the mode and the extra folders | the person's unfenced processes; a fenced agent cannot (`~/.config` is never granted, §5.1) | yes | independent of the broker; a Codex sandbox only narrows further |
| the holder's env file (`~/.config/agentbus/services/<p>.env`) | the project folder that gets the write grant | `agentbus up`, run by the person; a fenced agent cannot write it (same reason) | yes | same |
| the holder binary (`~/.local/share/agentbus/holder/<v>/agentbus`) | the helper that applies the fence | the installer, run by the person; not granted | yes | same |
| the `start` frame (role, profile, session) | which role starts | the dispatcher and busmon; an in-tree caller is refused (`holder/server.go:385`) | yes, once T2 is closed | same |
| `roles.toml`, `scripts/agent-launch`, the checkout's `agentbus` | nothing that widens the fence. The one value read is a Codex profile's `sandbox = "read-only"`, which can only narrow the project grant (§5.4) | any agent | they run inside the fence | — |
| the process environment (`AGENTBUS_FENCE…`) | nothing: `PersonOnly` keys ignore the environment (`config/keys.go:68-82`) | anyone | — | — |

**Read-back records: written by one side, read and acted on by the other.**

| Record | Written by | Read by, and what it decides | With the fence |
|---|---|---|---|
| context fill per session, `<cache>/agentbus/context/<session>.json` | `agentbus statusline` in a pane (`cmd/agentbus/quotacmd.go:156`) | the dispatcher, which publishes `{p}:context`; the urgent fill can lead to `/compact` (`internal/dispatchsvc/dispatchconfig.go:268`) | written in the fenced cache root. The dispatcher reads both roots, newest reading per session first (PR 3). That order uses `observed_at`, a time the agent writes, so an agent can still make its own reading win, as today. Agent-written today and after: **not widened, not closed** |
| Claude's rate windows, `<cache>/agentbus/quota-claude.json` | `agentbus statusline` in a pane (`cmd/agentbus/quotacmd.go:155`) | quota reads (`quota/config.go:149`): the dispatcher's drain and hold, busmon's quota table | as above: the fenced root, read beside the person's; **not widened, not closed** |
| `latest.json`, `models.json`, `redis-latest.json`, `client-codex.json`, `quota-openai.json`, `up-<p>.lock` in the person's `~/.cache/agentbus` | unfenced code: busmon, the dispatcher, `agentbus up` | busmon's update notice, model lists, `up`'s lock | **closed to fenced writes**: `~/.cache/agentbus` is never granted (§5.1), and a fenced pane writes only its own copies in the fenced root, which unfenced code never reads |
| the fenced client folder's `settings.json` | the holder, before each start; fenced agents can also write it (§6.1) | the next fenced client of that folder | rewritten whole at each start, and a change is named (§6.1) |
| the pane's folder and launch cache | the holder makes it; that pane writes it | only that pane | other panes have no grant on it |

- **Who matches.** The fence applies to every role the holder starts for the project, listed in
  §5.4. There is no per-role opt-out key in v1. An opt-out would be a new question for the person,
  not an agent's edit.
- **Granting a folder after a refusal is the person's act only.** They add the folder to
  `fence.extra_write` in `config.toml`. The refusal text names the exact line to add. No agent and
  no bus message writes that key.
- **busmon.** It shows the `fence.*` keys on the Settings page as `PersonOnly`: shown, never
  written there (`cmd/busmon/settings_page.go:35-37`).
  - No new busmon key is added. The page's existing bindings (`cmd/busmon/keys.go:477-497`:
    `enter` on a `PersonOnly` row only flashes "edit config.toml yourself",
    `cmd/busmon/settings_ui.go:499-500`) and their tests (`cmd/busmon/settings_page_test.go`)
    cover it.
  - PR 2 adds one case to that test file: a `fence.mode` row is not editable.

## 9. Footprint on a small PC

- **No daemon and no new process that stays.** The helper is the holder binary itself. It lives
  for the time of a dozen syscalls, then execs.
- **Memory:** the kernel keeps one ruleset per domain, a few kilobytes [inferred from the ruleset
  size: about 20 rules].
- **Disk:** only Q2's separate caches cost space: a second Go cache that grows with the agents'
  builds (§6.4). The pane's folder is removed when the pane ends.
- **Pure terminal:** everything is set in `config.toml` and shown in busmon's terminal UI. The
  one-time sign-in (§6.1) is a terminal command.
- **CPU:** Landlock checks a path at open, not at each read or write [kernel documentation;
  inferred for cost]. No measurable cost is expected; PR 2's test times a `go test ./bus/` run
  fenced and unfenced and records both.

## 10. Test plan (the disposable broker only)

Every Redis case uses `AGENTBUS_TEST_REDIS_URL` on a disposable `redis-server`, never the
production broker. Kernel tests skip, with a stated reason, when Landlock is absent. Tests run
under `agentbus run --cap`.

- **PR 1, `internal/fence` (pure, plus Linux):**
  - The plan builder: each §5.1 row from given facts, and the "never" list refused even when given
    (each path one case).
  - `extra_write` and `extra_connect` validation: symlink, not a folder, inside a "never" path,
    relative path; `extra_connect` = `/tmp`, `/run/user/<uid>` or a parent of them refused.
  - The pane's folder: made with `mkdtemp`, 0700. A name planted in advance (a symlink, or a
    folder owned by another mode) is refused, never followed.
  - Part detection with an injected probe: every §7.1 row, missing and present.
  - **The probe matrix as a Linux test.** The helper runs a child under a plan and the child tries
    P2 to P6 against **test-made** targets only:
    - a listening socket in a non-granted temp folder stands in for Docker, D-Bus and ssh-agent;
    - a test-made listening socket **directly under `/tmp`** (not in the pane's folder) stands in
      for tmux and X11, and must be refused, while a file write beside it is allowed;
    - **replacing that live socket (P13 as a test):** removing it is allowed. Binding a new one at
      its path, renaming, hard-linking or symlinking a pane socket there, and moving in a pane
      folder holding a socket are all refused. An unfenced client in the test then fails to
      connect, and never reaches the fenced child's listener;
    - a socket in the pane's folder: allowed;
    - a `sleep` started outside the fence;
    - a sentinel file outside the grant.

    The real `/run/user/<uid>/bus` is never touched by a test.
  - P7 with and without `TSYNC`.
- **PR 2, the holder:**
  - With a fake client role (the existing fake client, `holder/fakeclient_test.go`), `start` under
    `enforce`. The started process can reach the holder socket and the test broker. It cannot
    write the sentinel or connect the stand-in socket. An in-tree `start` stays refused.
  - `enforce` on an injected ABI 0 refuses with the named part. `auto` starts and logs it.
  - The order is scope, then fence, then launcher: the argv golden.
  - The plan never takes anything from `roles.toml` but the narrowing `sandbox = "read-only"`: a
    manifest with `fence` text changes nothing, and a `workspace-write` value gives no more than
    §5.1.
  - The env golden: `TMPDIR` and `AGENT_LAUNCH_CACHE` in the pane's folder; `XDG_CACHE_HOME`,
    `GOCACHE` and `GOMODCACHE` in the fenced root, whatever the person's Go env says.
  - Each `agentbus` command a role runs (from the skills), under the fence: none fails on a
    refused cache write.
- **PR 3, clients:**
  - A dry launch shows `CLAUDE_CONFIG_DIR` and `CODEX_HOME` set to the fenced folders.
  - `settings.json` is rewritten whole, with the tamper line.
  - Codex rules are written by the holder, and a fenced write to them is refused.
  - A fenced Codex role launches with `danger-full-access` only when the file and socket parts
    are in force; with either part missing, its own sandbox is kept.
  - A read-only Codex role (the `codex-review` profile) cannot write the project, `.git/hooks`,
    `.git/config` or `.git`'s root, but can make a review worktree in its pane's folder and run
    `go test` there (P12 as a test).
  - With `extensions.worktreeConfig` on, the `.git/worktrees/` grant is dropped and the notice says
    so.
  - The dispatcher reads the context fill from both roots, newest first.
  - A live check on the person's machine, put to them as a busmon ask with the steps inline:
    sign-in, then one fenced Claude and one fenced Codex pane through a full task.
- **Mutants**, run in my own detached worktree:
  - drop the `0x10000` right;
  - grant `$HOME`;
  - put the fence after the launcher;
  - read `fence.mode` from the environment;
  - give the connect right on `/tmp`;
  - keep `MAKE_SYM` or `REFER` on `/tmp` (each one alone lets the replacement test reach the
    child's listener);
  - let `sandbox = "workspace-write"` widen a grant;
  - grant `.git` instead of `.git/worktrees/` to the read-only role;
  - keep `XDG_CACHE_HOME` but drop the explicit `GOCACHE`.

  Each must fail a named test.
- **A week on agent-bus-monitor at `enforce`** before Q3's default moves. Every refusal seen is
  either a missing grant, which gets a PR, or a caught act, which goes to the person.

## 11. Build: small PRs, in series, each gated foureyes + reviewer-codex + security

1. **`internal/fence`:** the plan type and builder, part detection, the Linux apply on a locked
   thread, and the `__fence` helper subcommand. Also `agentbus fence probe`, which prints the ABI
   and the parts this kernel fences. Nothing is wired. Operator note fragment.
2. **The holder wiring:**
   - the `fence.*` keys (`config/keys.go`);
   - `TemplateLaunch.Command`'s prefix;
   - the TCP port list from the holder's broker URL;
   - start log and pane notice;
   - the busmon Settings rows (read-only);
   - default `off`.
3. **Client folders:**
   - the fenced Claude and Codex folders and `agentbus fence login`;
   - the holder writes their settings and Codex rules before the fence;
   - Codex's sandbox swap (§6.1) and the read-only grant (§5.4), as Q6 answers;
   - the trust read in the onboarding code reads the fenced folder;
   - each client's measured subfolders.
4. **Skills and the test broker:** worktrees under `.worktrees/` (docs, onboard, and any other
   `worktree add ../`); `--test-broker` in `$TMPDIR`; `docs/testing-redis.md` and the `CLAUDE.md`
   example.
5. **Caches:** the fenced cache root and its Go variables, or the shared caches if Q2 is B; the
   dispatcher reading both roots' context fill and rate windows.
6. **seccomp:** `TIOCSTI` and `TIOCLINUX` refused where `legacy_tiocsti` is not `0`. A hand-built
   filter that checks the architecture.
7. **Detection:** the digest of `.git/hooks`, `.git/config`, `.claude/`, the launcher and the
   installed `roles.toml`, taken by the holder at each start and compared by sentinel (§3.2).
8. **Later, if Q5 is A:** the read wall.

PR 1 can start now. The person put the fence after the onboarding work (evaluation Q2 B). Master
orders PRs 2 and 3 after onboarding-hardening's steps, because PR 3 touches its trust read.

## 12. Questions for the person (French-ready, recommended option first, one decision each)

**Q1. Fenced agents need their own Claude sign-in. Where?**
Under the fence, Claude cannot use your own `~/.claude` without opening your whole home folder.
Fenced agents need a Claude folder of their own, and you sign in there once.

- **A (recommended):** one folder for all the agents of this machine. You sign in once.
- **B:** one folder per project. More sign-ins, and each project is kept apart.

**Q2. Should agents get their own Go and npm caches?**
An agent that writes your caches could slip bad code into your own later builds.

- **A (recommended):** separate caches for agents. One slower first build, then a second cache
  that grows with what the agents build. Your own cache, 287 GB today, would then grow only with
  your own builds.
- **B:** share your caches. No second cache, with that risk.

**Q3. Once built, how should the fence start in a new project?**

- **A (recommended):** `auto` (fence what the kernel can, and say what it cannot), after one week
  at `enforce` on agent-bus-monitor.
- **B:** `off` unless you turn it on per project.
- **C:** `enforce` everywhere (a kernel without the fence refuses to start agents).

**Q4. master and docs push to GitHub. Should they be fenced too?**

- **A (recommended):** yes, with only your ssh-agent and port 22 opened for those two roles.
- **B:** leave master and docs unfenced.

**Q5. Should a later step also hide your secrets from agents' reads?**
In this first version, agents can still read `~/.ssh`, your `gh` sign-in and browser profiles.

- **A (recommended):** yes, as a later step, after a week of the first version.
- **B:** no.

**Q6. Codex cannot use its own sandbox inside the fence. What should Codex agents do?**
Codex protects itself with its own sandbox, and that sandbox cannot start inside the fence (we
tested it). So with the fence on, either Codex turns its sandbox off and the fence protects instead,
or Codex agents are left outside the fence.

- **A (recommended):** fence Codex agents, with Codex's own sandbox off. The read-only reviewer
  (`reviewer-codex`) gets a project it cannot write: not the files, and not git's hooks or
  settings. It reviews in a copy in its own temporary folder; the only place in git it may write
  is git's list of those copies. If
  the computer cannot fence fully, Codex keeps its own sandbox.
- **B:** leave Codex agents outside the fence, with their own sandbox as today.

## 13. Out of scope

- Services: the dispatcher, conductor and sentinel units. They already run under systemd, and they
  run no agent text.
- busmon and the person's terminals.
- Host-level network filtering. Landlock filters by port only.
- A private `/tmp` per agent (a mount namespace). Landlock cannot give it (P9); the pane's own
  folder and `TMPDIR` are what this spec offers instead.
- macOS enforcement (§7.3).
- Idea 3, a config folder per non-Anthropic Claude profile (evaluation §1.3): noted, and §6.1's
  folder takes it when a profile needs it.

## Appendix A. The probe (run in the scratchpad, 2026-12-05)

The program was built in its own module, with `golang.org/x/sys v0.47.0` from the module cache
(`GOFLAGS=-mod=mod GOPROXY=off`):

- `main.go` (P1 to P5, P8, plus the exec'd child of P2);
- `fx3/main.go`, `fx4*/main.go` (P13): a `TMPGRANT` folder with the `/tmp` rights less the
  connect right, `MAKE_SOCK`, `MAKE_SYM`, and with or without `REFER`; the checks are made by a
  Python script run with `-I` inside the fence;
- `fx2/main.go` (P12): as `fx`, with a second granted folder from `RW2` (all file rights, no
  connect), set to the scratch repository's `.git/worktrees`;
- `fx/main.go` (P9, P10): a minimal fence (`/` read and execute; `/dev`, `/tmp` and a work
  folder granted; `/proc` read, then writable), then exec of `bwrap` or `codex sandbox`;
- `nots/main.go` (P7);
- `pt/main.go` (P6).

The steps:

1. Listen on a pathname socket in the granted folder and on an abstract socket, before the fence.
2. Run every check once without the fence.
3. Create a ruleset that handles all filesystem rights through `IOCTL_DEV` plus `0x10000`, TCP bind
   and connect, and both scopes.
4. Grant `/` read and execute, the granted folder everything, and `/dev/tty` read, write and ioctl.
5. Set `no_new_privs`, then `restrict_self` (with `TSYNC` in `main.go`; without it, on a locked
   thread, in `nots/main.go`).
6. Run every check again, then exec `/bin/sh` to repeat the write checks in a child.

The output matched §2.2's table. P3b set `NO_RESOLVE=1` to leave `0x10000` out. P8 ran under a
Python `pty.spawn`, because no `script` binary is installed. PR 1 turns this probe into the Linux
test of §10, against test-made targets only.
