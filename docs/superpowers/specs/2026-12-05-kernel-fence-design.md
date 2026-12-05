# A kernel fence around agent panes (kernel-fence)

- Status: r1, spec only, for review (subject `kernel-fence-spec`: foureyes, reviewer-codex,
  security). Not built. Questions Q1 to Q5 (§12) are for the person.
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

Other facts about this host:

- `/proc/sys/kernel/yama/ptrace_scope` is `0`. **Without a fence, any agent can trace the person's
  own shells today.** P6 shows that the fence ends this.
- Claude Code writes `~/.claude.json` by writing a temp file next to it and renaming it over the
  original: there are 80+ leftover `~/.claude.json.tmp.<pid>.<hex>` files in `$HOME` (`ls -la ~`).
  - So a Claude using the person's folder needs create and rename rights on **`$HOME` itself**.
  - Landlock grants a right on a folder for everything under it. That grant would let an agent
    replace `~/.bashrc`.
  - **A fenced Claude cannot share the person's config.** See §6.1.
- Measured cache sizes: `~/.cache/go-build` 879M, `~/go/pkg/mod` 1.7G (`du -sh`).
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
  - A digest of `.git/hooks`, `.git/config`, `.claude/` and the launcher is taken by the holder,
    outside the fence, at each start.
  - Sentinel compares it at each review and names a change to master and the person.
  - That is detection, not prevention, and the spec says so.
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
   (including the Codex rules write and the bind), the client, its tools, MCP servers, `go test`,
   and `agentbus run --cap`. Landlock domains are inherited across fork and exec, and they stack
   (P2).
5. **Self-repair** relaunches through the holder's `start` (decision 2026-11-09), so it is fenced
   too.
6. **A person who runs `agent-launch` in their own terminal gets no fence.** That is the person's
   own act, and the start notice says it (§7.2).

Launcher writes that need a grant or a move (detail in §6.6):

- the launch cache in `~/.cache/agentbus`: granted;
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
| `/tmp` | all | Go's `TempDir`, Claude's `/tmp/claude-<uid>`, the disposable test broker's socket (`docs/testing-redis.md:21`) | fixed; per-agent `TMPDIR` later (§13) |
| `/dev/null`, `/dev/zero`, `/dev/urandom`, `/dev/tty`, `/dev/ptmx`, `/dev/pts` | read, write, ioctl on devices | terminals and the usual devices | fixed |
| the fenced client folder (§6.1) | all, except what §6.1 removes | the client's sessions and state | per client |
| the agent caches (§6.4) | all | Go build and module caches, npm | Q2 |
| `~/.cache/agentbus` | all | launch cache, attachments, context fill, sounds (§2.2 write list) | fixed |
| `$XDG_RUNTIME_DIR/agentbus/<project>/` | connect to sockets (bit `0x10000`) and read | the holder socket (`AGENTBUS_HOST`) | the holder's own socket path |
| `config.toml`'s `fence.extra_write` | all | a folder the person grants (§8) | `config.toml` only |

Nothing else under `$HOME` is writable. In particular these are **never** in a write grant, and a
test pins each one (§10):

- `~/.claude`, `~/.claude.json`, `~/.codex`;
- `~/.config` (agentbus's own folder included);
- `~/.ssh`, `~/.gnupg`;
- `~/.local` (the installed release and the holder binary);
- `~/.bashrc` and the other shell files.

### 5.2 Sockets and scopes

- **Pathname sockets:** only those under a grant that carries the connect right (bit `0x10000`):
  the holder's folder and `/tmp`, for the disposable test broker. The broker itself is on TCP here
  (§5.3).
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
  - The disposable test broker uses a unix socket under `/tmp`.
  - A test that binds TCP fails, and that failure becomes a named grant.
- **A remote broker over an SSH tunnel** is a local port, named the same way.

### 5.4 Per role

| Role | Difference | Why |
|---|---|---|
| master, docs | + `$SSH_AUTH_SOCK` (connect) and TCP 22, **only if Q4 is A** | they deliver and push (decision 2026-11-02, forge delivery) |
| every other role of the current `roles.toml` (`grep '^\[roles\.' roles.toml` at `9bf70c81`: `coder`, `coder2`, `foureyes`, `reviewer-codex`, `security`, `architect`, `sentinel`, `concierge`, `deploy`, `infra`, `ui-grok`, `ui-kimi`), and any added later | none | no push, no Docker, no ssh. `deploy` and `infra` may need Docker or ssh for their work: a question for the person when either is first fenced, not a grant here |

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
  - Codex's own sandbox (Landlock on Linux) nests inside ours [inferred from Landlock's stacking;
    PR 3's test runs Codex's `workspace-write` under the fence].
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
`redis-server` started by `agentbus` on a unix socket under the working folder
(`docs/testing-redis.md:21,39`). A role that truly needs Docker is a person's decision (§8,
`fence.extra_write` cannot grant a socket outside it; a role exception would be a new question).

### 6.4 Caches

- **The risk of shared caches.** A fenced agent that writes the person's `~/.cache/go-build` or
  `~/go/pkg/mod` can poison the person's own later builds. Go trusts its build cache and its module
  cache as written.
- **Q2 decides.** Recommended: agent caches of their own, under
  `~/.local/state/agentbus/fence/cache/`.
  - The holder sets `GOCACHE`, `GOMODCACHE` and `npm_config_cache` for the fenced pane.
  - The cost is one cold build, and disk measured at about 2.6G for this machine's current use
    (§2.2).

### 6.5 Signals and processes

- An agent can no longer kill a test broker started by another agent, or the person's processes
  (P6). It is the intended effect; a stale broker is cleaned by the person or by its starter.
- `agentbus run --cap` kills its own child, which is in the same fence, so it is not affected.

### 6.6 Launcher writes

| Write today | Under the fence |
|---|---|
| launch cache, `~/.cache/agentbus` (`rolecfg/launch.go:262`) | granted (§5.1) |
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

**The grant of authority.** Who can turn the fence off or widen it:

| Input | Names or proves | Who can write it | Holds with the fence on? | Under the broker ACL / a client sandbox |
|---|---|---|---|---|
| `config.toml` (`fence.*`) | the mode and the extra folders | the person's unfenced processes; a fenced agent cannot (`~/.config` is never granted, §5.1) | yes | independent of the broker; a Codex sandbox only narrows further |
| the holder's env file (`~/.config/agentbus/services/<p>.env`) | the project folder that gets the write grant | `agentbus up`, run by the person; a fenced agent cannot write it (same reason) | yes | same |
| the holder binary (`~/.local/share/agentbus/holder/<v>/agentbus`) | the helper that applies the fence | the installer, run by the person; not granted | yes | same |
| the `start` frame (role, profile, session) | which role starts | the dispatcher and busmon; an in-tree caller is refused (`holder/server.go:385`) | yes, once T2 is closed | same |
| `roles.toml`, `scripts/agent-launch`, the checkout's `agentbus` | nothing about the fence: never read for it | any agent | they run inside the fence | — |
| the process environment (`AGENTBUS_FENCE…`) | nothing: `PersonOnly` keys ignore the environment (`config/keys.go:68-82`) | anyone | — | — |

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
- **Disk:** only Q2's separate caches cost space. This machine's current use is about 2.6G
  (§2.2); a small project uses far less.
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
  - `extra_write` validation: symlink, not a folder, inside a "never" path, relative path.
  - Part detection with an injected probe: every §7.1 row, missing and present.
  - **The probe matrix as a Linux test.** The helper runs a child under a plan and the child tries
    P2 to P6 against **test-made** targets only:
    - a listening socket in a non-granted temp folder stands in for Docker, D-Bus and ssh-agent;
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
  - The argv never reads `roles.toml` for the plan: a manifest with `fence` text changes nothing.
- **PR 3, clients:**
  - A dry launch shows `CLAUDE_CONFIG_DIR` and `CODEX_HOME` set to the fenced folders.
  - `settings.json` is rewritten whole, with the tamper line.
  - Codex rules are written by the holder, and a fenced write to them is refused.
  - A live check on the person's machine, put to them as a busmon ask with the steps inline:
    sign-in, then one fenced Claude and one fenced Codex pane through a full task.
- **Mutants**, run in my own detached worktree:
  - drop the `0x10000` right;
  - grant `$HOME`;
  - put the fence after the launcher;
  - read `fence.mode` from the environment.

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
   - the trust read in the onboarding code reads the fenced folder;
   - each client's measured subfolders.
4. **Skills:** worktrees under `.worktrees/` (docs, onboard, and any other `worktree add ../`).
5. **Caches:** the agent caches, if Q2 is A.
6. **seccomp:** `TIOCSTI` and `TIOCLINUX` refused where `legacy_tiocsti` is not `0`. A hand-built
   filter that checks the architecture.
7. **Detection:** the digest of `.git/hooks`, `.git/config`, `.claude/` and the launcher, taken by
   the holder at each start and compared by sentinel (§3.2).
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

- **A (recommended):** separate caches for agents. One slower first build, about 2.6 GB of disk at
  today's use.
- **B:** share your caches. Faster and smaller, with that risk.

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

## 13. Out of scope

- Services: the dispatcher, conductor and sentinel units. They already run under systemd, and they
  run no agent text.
- busmon and the person's terminals.
- Host-level network filtering. Landlock filters by port only.
- A per-agent `TMPDIR`, which would narrow `/tmp`. Later, measured first.
- macOS enforcement (§7.3).
- Idea 3, a config folder per non-Anthropic Claude profile (evaluation §1.3): noted, and §6.1's
  folder takes it when a profile needs it.

## Appendix A. The probe (run in the scratchpad, 2026-12-05)

The program was built in its own module, with `golang.org/x/sys v0.47.0` from the module cache
(`GOFLAGS=-mod=mod GOPROXY=off`):

- `main.go` (P1 to P5, P8, plus the exec'd child of P2);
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
