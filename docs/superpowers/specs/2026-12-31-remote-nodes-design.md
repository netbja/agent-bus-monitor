# Remote nodes: heavy commands, then whole agents, on another machine

- Status: r5, for review; r3 and r5 answer the reviews of `be471cb1` and `9fda856b`. Nothing built. The person's answers and what is open: §11.
- Asked by the person, 2026-12-31: on a big project the laptop's CPU saturates; delegate agents to servers, PCs or other
  nodes, with the best of what Go offers.
- **Constraint of the person, 2026-12-31: the same product for a small laptop and for a very large server.** Nothing here is sized on one
  machine: limits come from the machine's own cores and memory, and each can be set (§3.1). *Host* below is the machine that holds the
  project, whatever its size; a *node* may be smaller or larger.
- Base read: `d4019c7a` (dev). Builds on [native-broker](2026-12-23-native-broker-design.md) §8 and §12 and on
  [agent-resource-limits](2026-11-25-agent-resource-limits-design.md) §6.
- Marks: **[measured]** by the author in a 4-core cloud container; **[code]** read at the base; **[assumed]** to be checked.
- Not here: TLS and paired devices, a broker on several machines, choosing a node by price or load, Windows nodes.

## 1. The short version

Three steps, each useful alone, cheapest first:

| | What moves | What stays on the host | Needs |
|---|---|---|---|
| **S. Slots** | nothing: a run waits its turn | everything | nothing |
| **R. Remote runs** | `agentbus run --cap` commands: tests, builds | agents, logins, broker, git, terminals | SSH, any broker |
| **A. Remote agents** | the client and all it starts | broker, dispatcher, holder, busmon, forge access | SSH, a native project, a login on the node |

A node is a machine reached by SSH with one `agentbus` binary on it. **It runs no service of ours and opens no port:** SSH starts
the binary, and it ends with the connection. One host drives the project; there is one broker and one dispatcher, as today.

**Today, with no code,** a whole project can live on a server: install agentbus and the clients there, then
`ssh -t user@server busmon`. The laptop then only draws a screen. That is the right answer when a project never needs the laptop's
own files or CPU, and with a large server it is often the simplest. This spec is for a project that stays on its host and overflows,
whatever the size of the host.

## 2. What uses the CPU

It says what helps **on a given machine**: other projects and other machines will differ, so agentbus shows each installation its own
split (`agentbus limits machine`, §3.1). One example, **on the person's laptop, 12 cores, 2026-12-31**, from the script below, since each agent was launched:

| | CPU | Capped runs | Other children | The client | Cores, average |
|---|---|---|---|---|---|
| coder | 279,717 s | 87 % | 12 % | 1 % | 0.65 |
| architect | 161,441 s | 84 % | 15 % | 1 % | 0.99 |
| foureyes | 85,711 s | 85 % | 14 % | 1 % | 0.83 |
| master | 42,243 s | 3 % | 81 % | 16 % | 0.10 |
| the 7 terminals | 576,473 s | **79 %** | 19 % | 2 % | |

At that moment the load was 24.0 on 12 cores, and some task waited for a CPU 54 % of the last 10 s. So:

- **There, S and R aim at the right thing**, and A would add at most the other 21 %. It says nothing of a small machine with many agents, whose
  memory the clients fill, or of a team that runs no heavy test. Whether code-intel ever ran there was not said: if it did, the
  79 % is an upper bound.
- **It is peaks, not a steady need.** Coder, architect and foureyes use about 2.1 cores of capped runs together, on average, idle time
  included. That is what slots smooth.
- **Running less counts as much as running elsewhere.** The architect's capped runs alone are about 135,000 s of CPU, near 150 times
  the whole suite as measured below (another machine: an order of magnitude). `CLAUDE.md`'s "test once, in scope" is the rule for it.

What was known before:

- The holder unit, every agent included, used 1 d 1 h 53 min of CPU in 21 h 46 min: 1.2 cores on average, with no split
  (resource-limits §1). An average hides the peaks.
- No CPU cap is set by default (`limits.command_cpu` = 0), and nothing limits how many capped runs go at once **[code]**. Each
  `go test` may compile on every core it finds, so agents testing together can ask for the whole machine several times over.
- This repository, on 4 cores **[measured]**:

| Command | Wall | CPU |
|---|---|---|
| `go build ./...`, empty cache | 26 s | 96 s |
| `go vet ./...` next | 16 s | 58 s |
| both again, nothing changed | 1.8 s | 3.4 s |
| `go test ./... -count=1` with its test Redis, stopped with 2 of its 90 packages still waiting | 875 s | 915 s |

So a whole suite is **about one core on average**: it waits a lot, and peaks while it compiles and links. Several at once add their
peaks. That is what slots smooth, and what R removes.

**The split can be read without sampling.** The kernel keeps a cgroup's CPU counter after its children are gone
**[measured]**, and a capped run gets a cgroup of its own beside the client's (`cmd-<pid>`, resource-limits §12). So for each agent:

- capped runs = the agent's counter minus its `client` leaf's: what **R** can move. **Exact only where code-intel never ran:** its
  `ci-<n>` cgroups sit beside the leaf too (`codeintel/memory.go`), and one that has ended leaves its CPU in the agent's counter;
- the client's children = the leaf's minus the client's own time: git, direct builds, a `gopls` the client started: only **A** moves them;
- the client itself: only **A**.

A read-only script does it at once; it goes to the person with this spec. With code-intel on (it is off by default), or a `ci-<n>` present,
it gives that column as an upper bound and draws no conclusion. **Reading it:** capped runs at
half of the agents' CPU or more: S and R serve that machine most. Less than half, or memory short because of the clients: A does.

busmon is not to be forgotten: it was measured at 2,580 s of CPU in 4,572 s on the person's laptop
([compose-input-latency](2026-12-15-compose-input-latency-design.md)), before that spec's fixes. No node removes that.

## 3. S: slots on the host

`limits.command_slots` (person only, this machine; `auto` by default, a number, or `off`): how many `agentbus run --cap` go at once, for all
projects. The next one waits, and says so on stderr:
`agentbus run: 2 runs are going, waiting for a slot (at most 10m)`.

- **A slot is a locked file**, `<state>/agentbus/slots/<n>`. No count to repair, no daemon.
- **The command holds the lock with its runner**, by inheriting the open file. A `kill -9` of `agentbus run` leaves the command running
  (its own process group, no parent-death signal), and the slot is freed only when the command ends too **[measured]**. On a normal end
  the runner unlocks, which frees it even if something the command left behind has the file open **[measured]**.
- **No polling.** A run first tries each slot without waiting. If all are taken, it waits behind one more lock, `queue`; the run at its head
  has one goroutine for each slot blocked in `flock`, the first to get one wins, and a later one gives its own back at once. So only one
  waiting process holds many threads. Tried with 256 slots and 296 runs: the 40 in excess all ran, 259 threads at most in one
  process, 5 ms of CPU for the longest wait **[measured]**.
  Without `queue`, tried with 8 processes on 2 slots, one killed with `-9`: its slot was handed on, and a wait costs 1 ms of CPU **[measured]**.
  The order is not strictly first come, first served.
- The time cap starts once the slot is held. A wait past `limits.command_wait` (10m) ends with **exit 75** and `not run`: never read
  as a failed test. A client whose own tool limit is shorter must run it in the background: the skills do not say so today, and step S
  adds it, once each client's limit is checked.
- **A run inside a capped run takes no second slot**, or it would wait for itself. The runner marks the command's environment
  (`AGENTBUS_RUN_SLOT`), and a run that finds the mark takes none and stays where it is, whatever `run.place` says. `caprun.nested` is not
  enough: it reads a `cmd-` or `ci-` cgroup, which macOS, a shell without a holder, a node and the check gate do not have. The mark is
  advisory, as cap C is.
- **The check gate** (`checkgate.go`) counts any status but 0 as a failed try, and its `check.timeout` (8m) is shorter than the wait. So it
  takes its slot itself, before that clock starts, and waits 30 s at most. No slot: no check is run, **no try is counted**, and the result is the
  existing `CheckUnverified`: the stop goes through and `request done` refuses until `agentbus check` passes. By hand, `agentbus check`
  waits as any run. Its script's own `run --cap` finds the mark, so no 75 comes from inside.

### 3.1 From a small laptop to a very large server

`auto` is computed at each run, from what this process may really use:

- **cores**: the smallest of the CPU affinity and every `cpu.max` from its cgroup up to the root. Go's own reading stops at the process's
  cgroup and ignores a quota set above it (Go 1.27.5, `internal/runtime/cgroup`), so agentbus walks up itself, and writes
  the quota it found on the run's own cgroup, where a Go program will see it;
- **memory**: three quarters of the smallest of `limits.holder_memory_high` (60 % of the RAM), `limits.holder_memory_max` (70 %) and every
  `memory.max` found the same way. The last quarter is the clients', so runs alone never reach the soft throttle;
- agentbus's own cgroups (`agentbus.slice` and below) are left out of both: their caps are derived from these, not the reverse.

```
slots          = max(1, min(cores / 4, memory / 4 GiB))              # rounded down
command_memory = min(memory / slots, limits.agent_memory_max)      # 30 % of the RAM: the run is inside its agent's cap
```

| Machine | Slots | Memory for a run | Today |
|---|---|---|---|
| 2 cores, 4 GB | 1 | 1.2 GB | no limit of runs; 8 GB each, more than it has |
| 4 cores, 8 GB | 1 | 2.4 GB | no limit; 8 GB |
| 4 cores, 16 GB | 1 | 4.8 GB | no limit; 8 GB |
| 12 cores, 62 GB | 3 | 9.3 GB | no limit; 8 GB |
| 128 cores, 1 TB | 32 | 14.4 GB | no limit; 8 GB, which holds a big test back |
| 128 cores, 1 TB, under a quota of 8 cores and 32 GB | 2 | 12 GB | the quota is not seen |

- **A key that is `off`** drops out of the smallest. With both holder keys off, `auto` still counts on 60 % of the RAM: the person removed a
  kernel cap, not the machine's size. With `limits.agent_memory_max` off, only `memory / slots` is left. `limits.command_memory = "off"` is no
  cap, as today.
- **A flag above an `auto` value is lowered, not refused.** The skill tells every agent to run a mutant with `--mem 4G`, over what `auto` gives
  under about 13.3 GB of RAM. The run starts at the `auto` value and says so: `agentbus run: --mem 4G lowered to 2.4G (auto on this machine)`.
  A flag above a value **the person set** is refused, as today, and so is `--mem off`.
- **`RLIMIT_AS` does not take the `auto` value.** It counts address space, not memory used: at 1.2 GiB, `go build` of an empty program failed 3
  times of 3, and passed at 1.6, 2.4, 4 and 8 GB **[measured]**. Where it is the only cap left, `auto` gives it the larger of the value and 8 GiB,
  today's default. So it only stops a runaway, and the real cap must come from a cgroup wherever there is one:
  - the check gate passes its cgroup root (`turnstop.go` gives none today), so its script gets a `cmd-<pid>` like any run;
  - `node serve` starts its runs with `systemd-run --user --scope` when the account has a user manager. An SSH session sits outside it, and
    `Classify` would answer `Outside`, so `serve` asks for the manager itself. `node check` says which cap a node has.
- On the smallest machines the agent's cap decides, and 1.2 GB may be too little for a big test: the person raises
  `limits.agent_memory_max`, or sends that test to a node.
- **No ceiling is written in the code.** Four cores a run is a guess **[assumed]**, to be measured in S under cgroup quotas of 2, 4 and 12 cores
  and on the largest machine at hand. A set number wins over `auto`, up or down.
- **Priority instead of a hard cap.** `agentbus.slice` gets a lower `CPUWeight` than the person's own programs, and a capped run's cgroup a lower
  `cpu.weight` than its client's. The kernel applies a weight only when the CPU is short: a laptop stays usable, and an idle server gives a
  run every core it has. Without cgroups (macOS, a plain shell), `nice 10`. How the desktop gains from it is **[assumed]**.
- `limits.command_cpu` stays off by default: a fixed number of cores would hold a big server back. Set, it makes a Go program use that many
  threads (Go 1.25 [1]). Its help still says that only `systemd-run` applies it, which step 4c of resource-limits changed **[code]**:
  corrected here.
- **Several people on one server:** the slots are one account's. An administrator's quota on each account is what divides the machine, and
  `auto` follows it. Without one, each sets a number.
- `limits.command_wait` and `limits.command_time` depend on the project, not on the machine: they stay plain settings.

`agentbus limits machine` (`agentbus limits` alone keeps printing the bus's own limits) prints what was found (cores, quota, memory), each value and where it comes from, the runs going and waiting, and the split
of §2. busmon's `Shift+C` shows the keys with the value `auto` gives here.

## 4. R: a capped run on a node

```
agentbus run --cap --on box -- go test ./... -count=1 -timeout 25m     # that node
agentbus run --cap -- go test ./...                                    # where run.place says
```

The command prints and exits as it does here. The agent changes nothing: the skills already require `run --cap` for every test.

### 4.1 Where it runs

| `run.place` (person only) | |
|---|---|
| `local`, the default | here |
| `auto` | here if a slot is free now; else the first node with one; else wait here |
| `node` | a node first; here if none has a slot or answers within 5 s |

With `limits.command_slots = "off"`, here is always free, so `auto` never leaves. A small laptop beside a big server wants `node`.

**One node or twenty, of any size.** The host asks all of them at once, each in a goroutine, for its free slots. Each computes its own (§3.1),
held there by the same file locks, so several hosts can share it. The one with the most free slots is taken, then the order of the
configuration; 1 s after the first yes, the silent ones are left out. A node that did not answer is not asked again for a minute.

**The end of a run always says where it ran**, on stderr:
`agentbus run: on box (linux/amd64, go1.27.5, 64 cores), tree 3f2a91c, waited 0s, sent 389 B`. A verdict that quotes a test quotes that line.

### 4.2 What is sent

Exactly the agent's worktree as it is, uncommitted changes included, and nothing that is both ignored and untracked:

1. a **temporary index** (`GIT_INDEX_FILE`), **a copy of the worktree's own**, `git add -A`, `write-tree`, `commit-tree`: a commit no branch names. The agent's index,
   branch and stash are not touched. From an empty index, a tracked file that `.gitignore` covers would be lost: 171 here, all the specs
   among them;
2. the node lists the snapshots it holds, and `git pack-objects --thin` makes a pack of what is missing;
3. the node runs `index-pack --fix-thin --strict` in its bare copy, then checks the snapshot out in a worktree of its own for this
   host, project and worktree, `git clean -fd` after it.

| Tried on this repository, over SSH on one machine **[measured]** | Snapshot | Pack | Sent | Receive | Check out |
|---|---|---|---|---|---|
| first time | 25 ms | 620 ms | 25.4 MB | 1.4 s | 249 ms |
| after two changed files | 24 ms | 7 ms | 389 bytes | 22 ms | 176 ms |

The two trees were then identical, but for one ignored, untracked folder (a test Redis's, `.tb-*`). A real network adds its delay and its bandwidth to the first line mostly.

- **Ignored files are not sent, and the run says so when it matters:** `.env`, `node_modules` and the like stay out of the pack.
  What the node itself made there (`node_modules`, `target/`, Go's cache) is kept from one run to the next: `clean` has no `-x`.
- **`run.prepare`** (project template): a command to run on the node before the first run, and again when the files it names change:
  `{command = ["npm", "ci"], when = ["package-lock.json"]}`. Go needs none: modules come from its proxy. A private module needs its own
  access on the node, and fails there with git's message.
- **Nothing comes back but the output and the exit status.** A command that writes files into the tree (`go generate`, golden files) is
  run here; `--on` says at the end how many tracked files the command changed on the node, and that they stay there.
- Submodules and Git LFS: refused by name in the first version, and run here under `auto`.
- **Environment:** a closed list (`LANG`, `LC_*`, `GOFLAGS`, `CGO_ENABLED`, `AGENTBUS_RELEASE_GATE`) plus the names in `run.env`. No
  `AGENT_BUS_*`, no token. `--test-broker` starts its Redis on the node, which must have one.
- **Another system:** `auto` and `node` choose only a node of the host's OS and architecture. `--on` accepts any, and the last line
  shows it. A macOS laptop with Linux nodes sets `run.any_platform = true`, knowingly.

### 4.3 The link

`ssh <node> agentbus node serve`, one connection for a run, our frames over its standard input and output.

- **The system's `ssh`, not a Go library.** It reads the person's `~/.ssh/config`, agent, hardware key, jump hosts and Tailscale names,
  and it is the one the person already trusts. `golang.org/x/crypto/ssh` would make us redo each.
- `BatchMode=yes`: it never asks. An unknown host key or a missing key is an error that names `agentbus node add`.
- **Connections are shared** (`ControlMaster`, `ControlPersist=60`): 223 ms for the first, 14 ms for the next **[measured]**, both on
  one machine.
- **The frames are the holder's** (length, type, payload, 1 MiB at most; `holder/wire.go`), moved to a small package both use:
  `hello`, `have`, `pack`, `run`, `out`, `err`, `signal`, `exit`. `hello` gives both builds and a protocol number.
- **A cut link ends the run.** A plain `ssh host cmd` leaves the command running on the node after a cut; a server that reads its
  standard input sees it end and kills the command's group **[both measured]**. `ServerAliveInterval=15`, three missed.
- **A run cut in the middle ends with exit 75** and `the link to box was lost: result unknown`. It is not run again by itself, nor
  counted as a failure.
- Ctrl-C, a client's stop or the time cap travel as `signal`. The node applies its own `limits.command_*`, and the smaller cap wins.

### 4.4 The node

```
agentbus node add box user@box     # in the person's own terminal
agentbus node list | check box | remove box
```

- `add` connects once, shows the host key's fingerprint through `ssh` itself, reads the system, and copies the binary: the same build
  for the same system, else the release's for that one, its SHA-256 checked as `agentbus update` does. It is one static file: 25 MB for
  linux/arm64 or darwin/arm64, built without cgo **[measured]**.
- **Versions:** a node with another protocol number is refused, in words, with `agentbus node check box --update`. It is never updated
  behind a run.
- It is written in this machine's `config.toml`, by the person only: `[nodes.box]` `ssh`, `slots` (`auto`, computed on the node: §3.1),
  `dir` (`~/.local/share/agentbus/node`).
- **Cleaning:** a worktree or a copy unused for 14 days is removed at the next `serve`. `node remove` lists what it would delete on the
  node, then asks.
- busmon: the Services page lists the nodes, with their runs and the last error. There is no permanent check: it shows the last use.

## 5. A: an agent on a node

### 5.1 The idea: the terminal stays, the client goes

The holder starts a role in a terminal here. For a role with `node = "box"`, what it starts is `agentbus node agent <role>`, which runs
`ssh -tt box …` in that same terminal:

```
host                                              box
 holder ─ terminal ─ agentbus node agent coder2
                        ├─ ssh -tt  ───────────►  sshd ─ agentbus node enter ─ claude / codex …
                        └─ gate  ◄── ssh -R ────  <run>/<nonce>.sock  ◄── agentbus status, request, subscribe
                             └─► broker.sock
```

So **everything that touches a terminal stays as it is**: the holder, the wake line, the one automated pane writer, `/clear`, screen
reading, attach and busmon see a terminal and its bytes. The other way, a holder on the node, would need a second `Host`, a dispatcher
that reads two machines and a rule for each cut. It is kept for later (§10) and buys one thing: an agent that survives a cut.

Tried **[measured]**: `ssh -tt` with a forced command and `-R` of a unix socket, a program on the node said `hello` to a real
`agentbus broker run` on the other side. Nothing was left on the node after the cut.

### 5.2 The gate: who is speaking

**Proposed on 2027-01-01, for review:** the gate of [external-agents](2027-01-01-external-agents-design.md) §5, in the broker, in place of this one.

A forwarded socket makes the node's agent look like the person's own `ssh` to the broker. And the rule that tells an agent from the
person walks `/proc` for a registered pid (`agentcaller.Ancestor`), which means nothing from another machine: **an agent that clears
`AGENT_BUS_AGENT` on a node would pass for the person.** So the socket forwarded is not the broker's but the gate's, one for each agent,
inside `agentbus node agent`:

- It binds the connection to its project and refuses every `Admin` operation, `export`, `save` and `restore`.
- Its answer to `hello` carries the **agent's name** (`agent`, a new additive member). `agentcaller` asks the connection first: with a
  name, the caller is that agent, whatever its environment says. This is stronger than what a local agent has today.
- It refuses a write that only the person's or another role's act makes: an entry with `typed` or `human`, the `*yes:*` records, and the
  records outside the role's list. That list is the inventory made for the reviewers' ACL (`bus/acl.go`), read by the gate; **no Redis
  ACL and no broker user comes back**.
- An entry whose author is not this agent is refused.

The gate is on the host, so a node cannot change it. It is a guard for the sensitive rules until the broker checks them (native-broker
§12), and it takes the same tests. **Only a coder's role may have a node in the first version**: `master`, `docs`, the reviewers and
sentinel stay on the host, and the roles check refuses anything else.

**A native project only.** The gate speaks the native broker's wire. A Redis project gets: `a remote agent needs the native broker`.

### 5.3 The code

The node has the bare copy and a worktree for the role, filled as in §4.2. The agent works, commits and tests there.

- `agentbus node sync`, on the node: receives the host's `origin/*` branches, and sends the role's branch. The gate takes the pack here
  (`index-pack --strict`), then moves `refs/heads/<branch>`: **forward only, never the project's base, `main`, or a branch checked out in
  another worktree**. The skill has it run before each `request done`, which refuses a head that the host does not have.
- So reviewers read the branch here, and master delivers from here, as today. **The node has no access to the forge**: no token, no `gh`.
- A role's local worktree and its node one are not both live: `agentbus node move coder2 box|local` syncs, refuses a dirty tree, then
  relaunches the role.

### 5.4 The client on the node

- The person installs the client there and signs in, once, in their own terminal. **agentbus never copies a login or a token.** `node
  check` says for each client: found, version, signed in or not known.
- The role's rendered template, skills and hooks are sent at each launch, from the host: one source.
- Sessions stay on the node. `--resume` works for the same node only.

### 5.5 What the host no longer sees by itself

| Read here today | On a node |
|---|---|
| the terminal's process is alive | unchanged: `agentbus node agent` is the registered pid |
| its background work, memory, CPU (`/proc`) | asked of the node on the same link, once a dispatcher pass; no answer = `?`, never idle |
| context fill and tokens (the client's local files) | the same answer carries them. **Without them the hand-off at 80 % does not come**, so step A2 is not done until they do |
| a capped run | runs on the node, under its caps and slots |

### 5.6 A cut, a lid closed

Short cuts are SSH's: three missed answers, 45 s. After that the terminal ends and the client gets `SIGHUP`, as when a pane closes.

- The dispatcher sees an ended terminal and relaunches the role with its session, by the self-repair that exists. **One wait is added:**
  while the node does not answer, the role is `node unreachable`, not dead: it is tried again after 1, 2, 5, then 10 minutes, and
  is not started here in its place, which would make two.
- **Two copies cannot run:** `node enter` holds a lock for its project and role, and a new one ends the old before it starts.
- Its messages wait in the broker. Its worktree is on the node's disk; a turn cut in the middle is redone by the resumed session.
- A closed laptop stops every agent, remote ones too. A team that must work with the laptop closed belongs on the server (§1).

## 6. Security

- **A node runs what the agents run, under the account given.** Whoever holds that node can read the code sent and, for A, use the
  client's login there. A machine of one's own, or one that is trusted; never a shared build host.
- `node add` proposes a separate account and a key of its own, and prints the line for `authorized_keys`, which the person installs:

  | For | Line |
  |---|---|
  | R | `restrict,command="agentbus node serve" ssh-ed25519 …` |
  | A | `restrict,pty,port-forwarding,command="agentbus node serve" ssh-ed25519 …` |

  The forced command reads what was asked (`SSH_ORIGINAL_COMMAND`) and takes two forms only: `serve`, and with the second line `enter
  <project> <role>` (§5.1).

  `restrict` alone refuses the forwarded socket, and the second line lets it through **[measured]**. It narrows what the key opens. It is
  no jail: running commands is what `serve` is for.
- **From the node to the host**, R opens nothing: output only, bytes that a terminal must not obey, so control sequences are filtered as
  for any command an agent reads. A opens the gate, and nothing else.
- Ignored files, tokens and the bus password are never sent. A secret that is *committed* is.
- `node.*`, `run.place` and `run.env` are the person's alone. An agent chooses only among nodes the person added.
- The conductor and master's release check run here, unless the person sets `run.place` for them.

## 7. What Go brings

| | Used for |
|---|---|
| one static binary for each system, no cgo | a node needs `sshd` and one file: no Docker, no runtime, no agent to install |
| goroutines and `context` | output, input, signals and the link's life of one run, each in its goroutine, ended together; no polling anywhere |
| `io.Reader`/`io.Writer` | the pack streams from `git` to `git` through SSH with no temporary file |
| `GOMAXPROCS` read from the cgroup (1.25) [1] | a CPU cap makes Go programs use fewer threads instead of being throttled |
| `os.Root` (1.24) | the node writes under its own folder only, whatever a path says |
| `testing/synctest` (1.25) | cuts, waits and the 1, 2, 5, 10 minutes tested without waiting |

**Not used, on purpose:**

- `GOCACHEPROG` [2], a Go build cache shared between machines: it saves compiling, not running tests, serves Go projects only, and a
  node could then put an object into the host's builds. The node's own cache stays warm already.
- gRPC, NATS, Nomad, Kubernetes, Docker: a service to run and a port to protect, for one person's two or three machines.
- `rsync`, `sshfs`, a network mount: slower on many small files, blind to what git ignores, and SQLite must not be on one.

## 8. Settings

| Key | Default | Who |
|---|---|---|
| `limits.command_slots`, `limits.command_wait` | `auto`, 10m | person, this machine |
| `limits.command_memory` | `auto`, in place of `8G`; a value already set stays | person, this machine |
| `run.place`, `run.any_platform`, `run.env` | `local`, false, empty | person, this machine |
| `run.prepare` | none | project template |
| `[nodes.<name>]` `ssh`, `slots`, `dir` | – | person, this machine |
| `[roles.<role>] node` | none | person |

With none of them set, only step S acts: the slots, the memory of a run and the weights. No node is used.

## 9. Order of work

One PR a step, into dev, each with its tests. Sizes are guesses.

| Step | What | Size | Done when |
|---|---|---|---|
| 0 | the measuring script, done on the person's host | – | §2 |
| S | slots, `auto`, the weights, `agentbus limits machine`, the wait, exit 75, the mark, the check gate, the skills' line, the help of `command_cpu` | medium | 8 runs on 2 slots, one runner killed: never more than 2 commands; the sizes of §3.1 |
| R1 | the frames' package; snapshot, pack, `node serve`, `run --on`; a node given by hand | medium | the same suite, here and there: same result, trees identical |
| R2 | `node add`, `check`, `list`, `remove`; `run.place`; the node's slots | medium | the cuts of the table below |
| R3 | `run.prepare`, busmon's nodes, the skills and the guide | small | an `npm` project runs on a node |
| **stop** | `agentbus limits machine` again, with R on, here and on other sizes of machine | – | **the person decides on A with figures** |
| A1 | the gate, `hello.agent`, `node agent`, one coder by hand | medium | a coder's whole request, from its wake to its verdict |
| A2 | `node sync`, `node move`, processes, context and tokens over the link | medium | a hand-off at 80 % on a node |
| A3 | cuts, the lock, `node unreachable` in health and busmon | medium | an hour of random cuts: never two, no message lost |

**Tests.** A node is this machine through a fake `ssh` on `PATH` that runs the command, so the suite needs no `sshd`. One test, on demand,
goes through a real one on 127.0.0.1. No test reaches a machine of the person's.

| Case | Wanted |
|---|---|
| a staged, an unstaged, a new, a deleted, an ignored file, **a tracked file that git ignores**, a mode, a link | the node's tree is the worktree's, without the ignored untracked one; index and branch unchanged here |
| `auto` on 1, 2, 4, 12, 128 and 512 cores, 2 GB to 4 TB, a quota on the cgroup, on its parent, none, unreadable | the formula of §3.1, never 0, no ceiling |
| each of `holder_memory_high`, `holder_memory_max`, `agent_memory_max`, `command_memory` off, and all of them | the rule of §3.1 for `off` |
| `--mem 4G` where `auto` gives 2.4G; where the person set 2G; `--mem off` | runs at 2.4G and says so; exit 2; exit 2 |
| **a real cold `go build`** at the value of 2 cores and 4 GB: in a cgroup, under `RLIMIT_AS`, in the check gate, through `node serve` | it passes in each |
| three nodes of 4, 16 and 128 cores; one silent; all full | the one with the most free slots; left out; here |
| the link cut before, during and after the run | run here; exit 75; the true status |
| `kill -9` of `ssh`, or of `agentbus run` during a remote run | nothing left on either side, the slot free |
| `kill -9` of the runner itself (`agentbus run` here, `node serve` there) | the command goes on as today, without its time cap; its slot is held until it ends |
| a run inside a run with one slot: under a holder, in a plain shell, on macOS, on a node, in the check gate | none waits for itself |
| the check gate with every slot taken | no try counted, `CheckUnverified`, `request done` refuses |
| the node's disk full; its clock an hour off; another protocol | said in words; no effect; refused |
| two agents, one node, one slot | one waits, neither sees the other's tree |
| a malformed or oversized pack, a path with `..`, a link out of the tree | refused, nothing written outside |
| on a node: `AGENT_BUS_AGENT` cleared, then `answer`, `verdict`, `plan load`, `deliver` | each refused by the gate |
| `node sync` to the base, backwards, to a branch checked out here | each refused |

## 10. Later

- An agent that survives a cut: a small holder on the node, and the terminal joined again. Only if A3 shows that cuts hurt, or for large nodes that
  hold many agents.
- A reviewer on a node, once the broker checks verdicts itself.
- A saturated host noticed by itself (`/proc/pressure/cpu`) and a For you card that proposes a node.
- TLS and paired devices: native-broker §12, unchanged. SSH covers this need.

## 11. For the person to decide

1. **The order: answered, 2026-12-31.** S, then R, then a stop; A is decided with figures. The constraint of the same day (one product,
   every size) does not change the order, but the question at the stop: A is no longer judged on this one laptop, where it would add
   little, but on what other installations need.
2. **Which nodes: answered, 2026-12-31.** One PC, x86_64, Debian 13, 4 older cores without hyper-threading, 15 GB, the person's own,
   also busy with another project's timers. `auto` gives it one slot: here it is an overflow rather than a relief: S does most of the work. It has Go
   (`GOTOOLCHAIN=auto`) and no `redis-server` outside a container, which `--test-broker` needs. Its everyday account is in the `docker`
   group, which is as good as root: a separate account for the node (§6).
3. **A coder only on a node, at first.** Proposed: yes. It limits the first version, not the design: other roles follow once the broker
   checks verdicts and approvals itself.
4. **`auto` by default: answered, 2026-12-31, yes**, so that an installation is right without a setting. It changes two defaults for everyone: runs can
   wait, and a run's memory follows the machine instead of the `8G` the person chose on 2026-11-25 (resource-limits §11, Q4).

## 12. Sources

1. <https://go.dev/doc/go1.25>, "Container-aware GOMAXPROCS".
2. <https://pkg.go.dev/cmd/go/internal/cacheprog>
3. <https://man.openbsd.org/sshd.8>, `restrict`, `command=`, `pty`, `port-forwarding`.

**Trials, 2026-12-31,** in a 4-core cloud container, OpenSSH 9.6, git 2.43, Go 1.27.5, `sshd` on 127.0.0.1: no real network, no macOS,
no agent client. The figures marked [measured] come from there; the laptop's (§2) from the person's own run.
